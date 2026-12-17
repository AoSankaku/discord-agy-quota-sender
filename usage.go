package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"

	d "github.com/bwmarrin/discordgo"
)

type group struct {
	Name    string
	Buckets []struct {
		Window   string
		Fraction *float64  `json:"remaining_fraction"`
		Reset    time.Time `json:"reset_time"`
	}
}

func parseUsage(raw []byte) ([]group, error) {
	var out struct {
		Status  string
		Command struct{ Data struct{ Groups []group } }
	}
	invalid := errors.New("invalid usage response")
	if json.Unmarshal(raw, &out) != nil || (out.Status != "" && out.Status != "SUCCESS") {
		return nil, invalid
	}
	groups := out.Command.Data.Groups
	if len(groups) == 0 || len(groups) > 25 {
		return nil, invalid
	}
	for _, g := range groups {
		if strings.TrimSpace(g.Name) == "" || len(g.Name) > 200 || len(g.Buckets) == 0 {
			return nil, invalid
		}
		for _, b := range g.Buckets {
			if strings.TrimSpace(b.Window) == "" || b.Fraction == nil || *b.Fraction < 0 || *b.Fraction > 1 {
				return nil, invalid
			}
		}
	}
	return groups, nil
}

// Preserve only JSON punctuation, even for truncated or non-JSON input.
func preview(raw []byte) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune("{}[]\":, ", r) {
			return r
		}
		return '*'
	}, string(raw[:min(len(raw), 160)]))
}

type language string

func (l language) tr(ja, en string) string {
	if l == "en" {
		return en
	}
	return ja
}

func (c config) agyEnv() []string {
	env := []string{}
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if !strings.EqualFold(key, "DISCORD_BOT_TOKEN") && !strings.EqualFold(key, fileStorageKey) {
			env = append(env, v)
		}
	}
	if c.fileStorage != "" {
		env = append(env, fileStorageKey+"="+c.fileStorage)
	}
	return env
}

func (c config) fetch(ctx context.Context, path string) ([]group, string) {
	l := c.language
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "usage", "--json")
	cmd.Env = c.agyEnv()
	cmd.WaitDelay = time.Second
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	err := cmd.Run()
	groups, parseErr := parseUsage(stdout.Bytes())
	if err != nil || parseErr != nil {
		output := strings.ToLower(stdout.String())
		if strings.Contains(output, "agy login") || strings.Contains(output, "not logged in") || strings.Contains(output, "unauthenticated") {
			return nil, l.tr("agy の認証が必要です。サーバーで agy login --no-browser を実行してください。", "Sign in on the server with agy login --no-browser.")
		}
	}
	if err != nil {
		switch {
		case ctx.Err() != nil:
			return nil, l.tr("agy が15秒以内に応答しませんでした。再度更新してください。", "agy timed out after 15 seconds. Try refreshing again.")
		case errors.Is(err, exec.ErrNotFound), errors.Is(err, os.ErrNotExist), errors.Is(err, os.ErrPermission):
			return nil, l.tr("agy を起動できません。AGY_PATH と実行権限を確認してください。", "Cannot start agy. Check AGY_PATH and execute permissions.")
		default:
			return nil, l.tr("agy の実行に失敗しました。サーバーで agy login --status と通信状態を確認してください。", "agy failed. Check agy login --status and server connectivity.")
		}
	}
	if parseErr != nil {
		log.Printf("invalid agy JSON (masked prefix) %q", preview(stdout.Bytes()))
		return nil, l.tr("残枠を読み取れません。agy のバージョンとログイン状態を確認してください。", "Cannot read quotas. Check the agy version and login status.")
	}
	return groups, ""
}

func (l language) weeklyRemaining(left time.Duration) string {
	hours := int(left / time.Hour)
	if hours >= 24 {
		return fmt.Sprintf(l.tr("（取得時点で残り%d日と%d時間）", " (%dd %dh left when fetched)"), hours/24, hours%24)
	}
	if hours == 0 {
		return fmt.Sprintf(l.tr("（取得時点で残り%d分）", " (%dm left when fetched)"), int(left/time.Minute))
	}
	return fmt.Sprintf(l.tr("（取得時点で残り%d時間%d分）", " (%dh %dm left when fetched)"), hours, int(left/time.Minute)%60)
}

func (l language) panel(groups []group, problem string, at time.Time) *d.MessageEmbed {
	e := &d.MessageEmbed{Title: l.tr("Antigravity の残枠", "Antigravity remaining quota"), Description: problem}
	if problem != "" {
		return e
	}
	e.Description = fmt.Sprintf("%s <t:%d:R>", l.tr("最終取得", "Last fetched"), at.Unix())
	size := len(e.Title) + len(e.Description)
	for _, g := range groups {
		var lines []string
		for _, b := range g.Buckets {
			window := b.Window
			switch window {
			case "weekly":
				window = l.tr("週次", "Weekly")
			case "5h":
				window = l.tr("5時間", "5 hours")
			}
			pct := int(math.Round(*b.Fraction * 100))
			n := int(math.Round(*b.Fraction * 10))
			bar := strings.Repeat("█", n) + strings.Repeat("░", 10-n)
			reset := l.tr("時刻不明", "unknown")
			if b.Reset.Unix() > 0 {
				reset = fmt.Sprintf("<t:%d:R>", b.Reset.Unix())
				if left := b.Reset.Sub(at); b.Window == "weekly" && left >= time.Minute {
					reset += l.weeklyRemaining(left)
				}
			}
			lines = append(lines, fmt.Sprintf("%s  `%s %d%%`\n%s %s", window, bar, pct, l.tr("リセット", "Reset"), reset))
		}
		value := strings.Join(lines, "\n\n")
		size += len(g.Name) + len(value)
		if len(value) > 1024 || size > 6000 {
			return &d.MessageEmbed{Title: e.Title, Description: l.tr("残枠の情報が Discord の表示上限を超えました。", "Quota data exceeds Discord's display limit.")}
		}
		e.Fields = append(e.Fields, &d.MessageEmbedField{Name: g.Name, Value: value})
	}
	return e
}

func (l language) buttons() []d.MessageComponent {
	return []d.MessageComponent{d.ActionsRow{Components: []d.MessageComponent{
		d.Button{CustomID: "agy:refresh", Label: l.tr("更新", "Refresh"), Emoji: &d.ComponentEmoji{Name: "🔄"}, Style: d.PrimaryButton},
		d.Button{CustomID: "agy:force", Label: l.tr("強制更新", "Force refresh"), Emoji: &d.ComponentEmoji{Name: "⚡"}, Style: d.SecondaryButton},
	}}}
}
