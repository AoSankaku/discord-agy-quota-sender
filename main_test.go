package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	d "github.com/bwmarrin/discordgo"
)

const sample = `{"status":"SUCCESS","unknown":42,"command":{"data":{"groups":[{"name":"Gemini","buckets":[{"window":"weekly","remaining_fraction":0.6,"reset_time":"2026-12-17T00:00:00Z"},{"window":"5h","remaining_fraction":1,"reset_time":"1970-01-01T00:00:00Z"}]}]}}}`

func TestAgyStorage(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("DISCORD_BOT_TOKEN", "test-only")
	t.Setenv("DISCORD_CHANNEL_ID", "123")
	t.Setenv(fileStorageKey, "")
	if err := os.Unsetenv(fileStorageKey); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		c, err := loadConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		var values []string
		for _, entry := range c.agyEnv() {
			key, value, _ := strings.Cut(entry, "=")
			if strings.EqualFold(key, "DISCORD_BOT_TOKEN") {
				t.Fatal("Discord token passed to agy")
			}
			if strings.EqualFold(key, fileStorageKey) {
				values = append(values, value)
			}
		}
		if strings.Join(values, ",") != want || (want == "" && len(values) != 0) {
			t.Fatalf("storage settings %q, want %q", values, want)
		}
	}
	check("")
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(fileStorageKey+"=true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("true")
	t.Setenv(fileStorageKey, "false")
	check("false")
	t.Setenv(fileStorageKey, "1")
	if _, err := loadConfig(dir); err == nil {
		t.Fatal("accepted ambiguous storage mode")
	}
}

func TestWeeklyReset(t *testing.T) {
	groups, err := parseUsage([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	reset := groups[0].Buckets[0].Reset
	groups[0].Buckets[1].Reset = reset
	for _, tc := range []struct {
		left   time.Duration
		ja, en string
	}{
		{77*time.Hour + 59*time.Minute, "3日と5時間", "3d 5h"},
		{24 * time.Hour, "1日と0時間", "1d 0h"},
		{23*time.Hour + 59*time.Minute, "23時間59分", "23h 59m"},
		{15 * time.Minute, "15分", "15m"},
		{time.Second, "", ""},
		{-time.Hour, "", ""},
	} {
		for lang, want := range map[language]string{"ja": tc.ja, "en": tc.en} {
			value := lang.panel(groups, "", reset.Add(-tc.left)).Fields[0].Value
			weekly, short, ok := strings.Cut(value, "\n\n")
			marker := lang.tr("取得時点", "when fetched")
			if !ok || !strings.Contains(weekly, want) || strings.Contains(weekly, marker) != (want != "") || strings.Contains(short, marker) || strings.Count(value, "<t:1797465600:R>") != 2 {
				t.Fatal(tc.left, value)
			}
		}
	}
}

func TestAutoRefresh(t *testing.T) {
	t.Setenv("DISCORD_BOT_TOKEN", "test")
	t.Setenv("DISCORD_CHANNEL_ID", "12")
	dir := t.TempDir()
	for setting, want := range map[string]time.Duration{"": 5 * time.Minute, "0": 0, "90": 90 * time.Second, "-1": -1, "oops": -1} {
		t.Setenv("AUTO_REFRESH_SECONDS", setting)
		c, err := loadConfig(dir)
		if (err != nil) != (want < 0) || (err == nil && c.autoRefresh != want) {
			t.Fatalf("setting %q: interval %v, error %v", setting, c.autoRefresh, err)
		}
	}
	for _, interval := range []time.Duration{5 * time.Minute, 0} {
		synctest.Test(t, func(t *testing.T) {
			b := fakeBot(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			b.ctx, b.message, b.autoRefresh = ctx, "55", interval
			b.ttl = time.Hour
			b.nextForce = time.Now().Add(time.Hour)
			b.refresh(false)
			start := b.fetched
			edits := 0
			b.session.Client.Transport = transport(func(r *http.Request) (*http.Response, error) {
				if r.Method != "PATCH" || !strings.HasSuffix(r.URL.Path, "/channels/12/messages/55") {
					t.Errorf("unexpected edit %s %s", r.Method, r.URL.Path)
				}
				edits++
				return reply(200, "{}")
			})
			go b.runAutoRefresh()
			synctest.Wait()
			time.Sleep(5*time.Minute - time.Second)
			synctest.Wait()
			if edits != 0 {
				t.Fatal("early refresh")
			}
			time.Sleep(time.Second)
			synctest.Wait()
			if interval == 0 {
				if edits != 0 || b.fetched != start {
					t.Fatal("disabled refresh")
				}
				return
			}
			if edits != 1 || b.fetched == start || b.nextForce != start.Add(time.Hour) {
				t.Fatal("cache or cooldown changed scheduled refresh")
			}
			b.mu.Lock()
			time.Sleep(interval)
			synctest.Wait()
			b.mu.Unlock()
			if edits != 1 {
				t.Fatal("concurrent refresh")
			}
			time.Sleep(interval)
			synctest.Wait()
			if edits != 2 {
				t.Fatal("refresh did not resume")
			}
		})
	}
}

func TestUsage(t *testing.T) {
	groups, err := parseUsage([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	e := language("ja").panel(groups, "", time.Unix(100, 0))
	value := e.Fields[0].Value
	if !strings.Contains(e.Description, "<t:100:R>") || !strings.Contains(value, "██████░░░░ 60%") || !strings.Contains(value, "<t:1797465600:R>") || !strings.Contains(value, "時刻不明") {
		t.Fatal(e.Description, value)
	}
	for _, bad := range []string{"{}", "not json", strings.Replace(sample, "0.6", "null", 1), strings.Replace(sample, "0.6", "2", 1)} {
		if _, err := parseUsage([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	if strings.Contains(preview([]byte(`{"token":"secret"`)), "secret") {
		t.Fatal("leak")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func reply(code int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}
func fakeBot(t *testing.T) *bot {
	s, err := d.New("Bot test")
	if err != nil {
		t.Fatal(err)
	}
	return &bot{config: config{channel: "12", state: filepath.Join(t.TempDir(), "state.json"), ttl: time.Minute}, ctx: context.Background(), session: s, query: func(context.Context, string) ([]group, string) { g, _ := parseUsage([]byte(sample)); return g, "" }}
}

func TestStartup(t *testing.T) {
	b := fakeBot(t)
	var calls string
	b.session.Client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		calls += r.Method
		switch calls {
		case "POST":
			return reply(200, `{"id":"55"}`)
		case "POSTPATCH":
			return reply(200, `{"id":"55"}`)
		case "POSTPATCHPATCH":
			return reply(403, `{"code":50013}`)
		case "POSTPATCHPATCHPATCH":
			return reply(404, `{"code":10008}`)
		case "POSTPATCHPATCHPATCHPOST":
			return reply(200, `{"id":"56"}`)
		}
		t.Fatalf("unexpected requests %s", calls)
		return nil, nil
	})
	for _, want := range []string{"55", "55", "", "56"} {
		b.message = ""
		if err := b.startup(); (err != nil) != (want == "") || b.message != want {
			t.Fatal(calls, err, b.message)
		}
	}
	raw, _ := os.ReadFile(b.state)
	if !strings.Contains(string(raw), `"12":"56"`) {
		t.Fatal(string(raw))
	}
}

func TestInteractions(t *testing.T) {
	b := fakeBot(t)
	b.message = "55"
	b.allowed = map[string]bool{"7": true}
	i := &d.InteractionCreate{Interaction: &d.Interaction{ID: "1", ChannelID: "12", Message: &d.Message{ID: "55"}, Type: d.InteractionMessageComponent, Member: &d.Member{User: &d.User{ID: "8"}}, Data: d.MessageComponentInteractionData{CustomID: "agy:refresh"}}}
	var events string
	b.session.Client.Transport = transport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "PATCH" {
			events += "edit "
			return reply(200, "{}")
		}
		var body struct {
			Type  int
			Data  d.InteractionResponseData
			Flags d.MessageFlags
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		switch {
		case body.Type == 6:
			events += "ack "
		case body.Type == 4 && body.Data.Flags == d.MessageFlagsEphemeral:
			events += "deny "
		case body.Flags == d.MessageFlagsEphemeral:
			events += "notice "
		default:
			t.Fatal(body)
		}
		return reply(200, "{}")
	})
	query := b.query
	b.query = func(ctx context.Context, path string) ([]group, string) { events += "fetch "; return query(ctx, path) }
	click := func(want string) {
		t.Helper()
		events = ""
		b.handle(b.session, i)
		if events != want {
			t.Fatalf("got %q want %q", events, want)
		}
	}
	click("deny ")
	i.Member.User.ID = "7"
	click("ack fetch edit ")
	click("ack edit ")
	b.fetched = time.Now().Add(-time.Hour)
	click("ack fetch edit ")
	i.Data = d.MessageComponentInteractionData{CustomID: "agy:force"}
	click("ack fetch edit ")
	click("ack notice ")
	b.nextForce = time.Time{}
	b.mu.Lock()
	click("ack notice ")
	b.mu.Unlock()
	click("ack fetch edit ")
}
