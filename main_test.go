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
