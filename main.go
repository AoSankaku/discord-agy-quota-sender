package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	d "github.com/bwmarrin/discordgo"
	"github.com/joho/godotenv"
)

const fileStorageKey = "AGY_CLI_FORCE_FILE_TOKEN_STORAGE"

type config struct {
	language
	token, channel, path, state string
	allowed                     map[string]bool
	ttl                         time.Duration
	autoRefresh                 time.Duration
	fileStorage                 string
}

func validID(s string) bool {
	n, err := strconv.ParseUint(s, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == s
}

func loadConfig(dir string) (config, error) {
	env, err := godotenv.Read(filepath.Join(dir, ".env"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return config{}, errors.New("cannot read or parse .env")
	}
	get := func(key, fallback string) string {
		v, ok := os.LookupEnv(key)
		if !ok {
			v = env[key]
		}
		if v == "" {
			return fallback
		}
		return strings.TrimSpace(v)
	}
	c := config{language: language(get("BOT_LANGUAGE", "ja")), token: get("DISCORD_BOT_TOKEN", ""), channel: get("DISCORD_CHANNEL_ID", ""), path: get("AGY_PATH", "agy"), state: filepath.Join(dir, "state.json"), allowed: map[string]bool{}}
	if c.token == "" || !validID(c.channel) {
		return c, errors.New("check DISCORD_BOT_TOKEN and DISCORD_CHANNEL_ID")
	}
	if c.language != "ja" && c.language != "en" {
		return c, errors.New("invalid BOT_LANGUAGE")
	}
	c.fileStorage = strings.ToLower(get(fileStorageKey, ""))
	if c.fileStorage != "" && c.fileStorage != "true" && c.fileStorage != "false" {
		return c, errors.New(fileStorageKey + " must be true or false")
	}
	seconds, err := strconv.ParseInt(get("CACHE_TTL_SECONDS", "60"), 10, 32)
	if err != nil || seconds < 1 {
		return c, errors.New("invalid CACHE_TTL_SECONDS")
	}
	c.ttl = time.Duration(seconds) * time.Second
	seconds, err = strconv.ParseInt(get("AUTO_REFRESH_SECONDS", "300"), 10, 32)
	if err != nil || seconds < 0 {
		return c, errors.New("invalid AUTO_REFRESH_SECONDS")
	}
	c.autoRefresh = time.Duration(seconds) * time.Second
	if ids := get("ALLOWED_USER_IDS", ""); ids != "" {
		for _, id := range strings.Split(ids, ",") {
			id = strings.TrimSpace(id)
			if !validID(id) {
				return c, errors.New("invalid ALLOWED_USER_IDS")
			}
			c.allowed[id] = true
		}
	}
	return c, nil
}

type bot struct {
	config
	ctx                context.Context
	session            *d.Session
	message            string
	mu                 sync.Mutex
	cached             *d.MessageEmbed
	fetched, nextForce time.Time
	query              func(context.Context, string) ([]group, string)
}

// Caller holds mu through the Discord edit so an older result cannot overwrite a newer one.
func (b *bot) refresh(force bool) (*d.MessageEmbed, string) {
	now := time.Now()
	if force {
		if now.Before(b.nextForce) {
			return nil, fmt.Sprintf(b.tr("次の強制更新は <t:%d:R> です。", "Force refresh available <t:%d:R>."), b.nextForce.Unix())
		}
		b.nextForce = now.Add(30 * time.Second)
	} else if b.cached != nil && now.Sub(b.fetched) < b.ttl {
		return b.cached, ""
	}
	return b.fetchPanel(), ""
}

func (b *bot) fetchPanel() *d.MessageEmbed {
	groups, problem := b.query(b.ctx, b.path)
	at := time.Now()
	panel := b.panel(groups, problem, at)
	b.cached = nil
	if problem == "" {
		b.cached = panel
		b.fetched = at
	}
	return panel
}

func (b *bot) runAutoRefresh() {
	if b.autoRefresh == 0 {
		<-b.ctx.Done()
		return
	}
	ticker := time.NewTicker(b.autoRefresh)
	defer ticker.Stop()
	for {
		select {
		case <-b.ctx.Done():
			return
		case <-ticker.C:
			if b.ctx.Err() != nil || !b.mu.TryLock() {
				continue
			}
			panel := b.fetchPanel()
			err := b.edit(b.message, panel)
			b.mu.Unlock()
			if err != nil && b.ctx.Err() == nil {
				log.Print(discordError(err))
			}
		}
	}
}

func (b *bot) edit(id string, e *d.MessageEmbed) error {
	buttons := b.buttons()
	_, err := b.session.ChannelMessageEditComplex(&d.MessageEdit{ID: id, Channel: b.channel, Embeds: &[]*d.MessageEmbed{e}, Components: &buttons}, d.WithContext(b.ctx))
	return err
}

func discordError(err error) string {
	var rest *d.RESTError
	if errors.As(err, &rest) && rest.Message != nil {
		return fmt.Sprintf("Discord error %d", rest.Message.Code)
	}
	return fmt.Sprintf("Discord request failed (%T)", err)
}

func (b *bot) startup() error {
	ids := map[string]string{}
	raw, err := os.ReadFile(b.state)
	if err == nil {
		if json.Unmarshal(raw, &ids) != nil || ids == nil {
			return errors.New("invalid state.json")
		}
		for ch, id := range ids {
			if !validID(ch) || !validID(id) {
				return errors.New("invalid state.json IDs")
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	e, _ := b.refresh(false)
	if id := ids[b.channel]; id != "" {
		err = b.edit(id, e)
		if err == nil {
			b.message = id
			return nil
		}
		var rest *d.RESTError
		if !errors.As(err, &rest) || rest.Message == nil || rest.Message.Code != d.ErrCodeUnknownMessage {
			return errors.New(discordError(err))
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(b.state), "state.json.*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	msg, err := b.session.ChannelMessageSendComplex(b.channel, &d.MessageSend{Embeds: []*d.MessageEmbed{e}, Components: b.buttons()}, d.WithContext(b.ctx), d.WithRestRetries(0))
	if err != nil {
		return errors.New(discordError(err))
	}
	b.message = msg.ID
	ids[b.channel] = msg.ID
	log.Printf("created panel %s in channel %s", msg.ID, b.channel)
	if err = json.NewEncoder(tmp).Encode(ids); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), b.state)
}

func (b *bot) handle(s *d.Session, i *d.InteractionCreate) {
	if i.Type != d.InteractionMessageComponent || i.ChannelID != b.channel || i.Message == nil || i.Message.ID != b.message {
		return
	}
	id := i.MessageComponentData().CustomID
	if id != "agy:refresh" && id != "agy:force" {
		return
	}
	user := i.User
	if i.Member != nil {
		user = i.Member.User
	}
	if len(b.allowed) > 0 && (user == nil || !b.allowed[user.ID]) {
		err := s.InteractionRespond(i.Interaction, &d.InteractionResponse{Type: d.InteractionResponseChannelMessageWithSource, Data: &d.InteractionResponseData{Content: b.tr("このパネルを操作する権限がありません。", "You cannot use this panel."), Flags: d.MessageFlagsEphemeral}})
		if err != nil {
			log.Print(discordError(err))
		}
		return
	}
	if err := s.InteractionRespond(i.Interaction, &d.InteractionResponse{Type: d.InteractionResponseDeferredMessageUpdate}); err != nil {
		log.Print(discordError(err))
		return
	}
	notify := func(text string) {
		_, err := s.FollowupMessageCreate(i.Interaction, true, &d.WebhookParams{Content: text, Flags: d.MessageFlagsEphemeral})
		if err != nil {
			log.Print(discordError(err))
		}
	}
	if !b.mu.TryLock() {
		notify(b.tr("更新中です。完了までお待ちください。", "Refresh in progress. Please wait."))
		return
	}
	defer b.mu.Unlock()
	e, notice := b.refresh(id == "agy:force")
	if notice != "" {
		notify(notice)
		return
	}
	if err := b.edit(b.message, e); err != nil {
		log.Print(discordError(err))
		notify(b.tr("パネルを更新できませんでした。再度お試しください。", "Panel update failed. Try again."))
	}
}

func run() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	c, err := loadConfig(filepath.Dir(exe))
	if err != nil {
		return err
	}
	s, err := d.New("Bot " + c.token)
	if err != nil {
		return errors.New("Discord initialization failed")
	}
	s.Identify.Intents = d.IntentsNone
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	b := &bot{config: c, ctx: ctx, session: s, query: c.fetch}
	if err = b.startup(); err != nil {
		return err
	}
	s.AddHandler(b.handle)
	if err = s.Open(); err != nil {
		return errors.New(discordError(err))
	}
	defer s.Close()
	log.Print("Gateway connected")
	b.runAutoRefresh()
	b.mu.Lock()
	b.mu.Unlock()
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
