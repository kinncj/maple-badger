package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/kinncj/maple-badger/app/companion/core/pairing"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

// Client is a thin typed wrapper over the companion API.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// APIError carries the HTTP status and error kind returned by the server.
type APIError struct {
	Status  int
	Kind    string `json:"error"`
	Message string `json:"message"`
	State   string `json:"state"`
}

func (e *APIError) Error() string { return fmt.Sprintf("%s (%d): %s", e.Kind, e.Status, e.Message) }

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("companion unreachable at %s: %w", c.BaseURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		e := &APIError{Status: resp.StatusCode}
		_ = json.NewDecoder(resp.Body).Decode(e)
		return e
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

func (c *Client) Ask(ctx context.Context, sessionID, agent, pane, question string, choices []string, ttl time.Duration) (requests.Request, error) {
	return c.Create(ctx, requests.NewRequest{SessionID: sessionID, Agent: agent, HerdrPane: pane, Question: question, Choices: choices, TTL: ttl})
}

// Create asks a question with every option: multi-select, free text.
func (c *Client) Create(ctx context.Context, n requests.NewRequest) (requests.Request, error) {
	var out requests.Request
	err := c.do(ctx, http.MethodPost, "/v1/requests", map[string]any{
		"session_id": n.SessionID, "agent": n.Agent, "herdr_pane": n.HerdrPane,
		"question": n.Question, "choices": n.Choices, "multi": n.Multi, "free_text": n.FreeText,
		"ttl_seconds": int(n.TTL.Seconds()),
	}, &out)
	return out, err
}

// WaitDone long-polls until the request leaves pending or ctx ends.
func (c *Client) WaitDone(ctx context.Context, id string) (requests.Request, error) {
	for {
		var out requests.Request
		if err := c.do(ctx, http.MethodGet, "/v1/requests/"+id+"/wait?timeout=60", nil, &out); err != nil {
			return out, err
		}
		if out.State != requests.Pending {
			return out, nil
		}
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
	}
}

func (c *Client) Get(ctx context.Context, id string) (requests.Request, error) {
	var out requests.Request
	return out, c.do(ctx, http.MethodGet, "/v1/requests/"+id, nil, &out)
}

func (c *Client) List(ctx context.Context, all bool) ([]requests.Request, error) {
	var out struct {
		Requests []requests.Request `json:"requests"`
	}
	path := "/v1/requests"
	if all {
		path += "?state=all"
	}
	return out.Requests, c.do(ctx, http.MethodGet, path, nil, &out)
}

func (c *Client) Answer(ctx context.Context, id, sessionID string, version, choice int, by string) (requests.Request, error) {
	var out requests.Request
	return out, c.do(ctx, http.MethodPost, "/v1/requests/"+id+"/answer", map[string]any{
		"session_id": sessionID, "version": version, "choice_index": choice, "by": by,
	}, &out)
}

// AnswerMany answers a multi-select question with several choice indexes.
func (c *Client) AnswerMany(ctx context.Context, id, sessionID string, version int, choices []int, by string) (requests.Request, error) {
	var out requests.Request
	return out, c.do(ctx, http.MethodPost, "/v1/requests/"+id+"/answer", map[string]any{
		"session_id": sessionID, "version": version, "choice_indexes": choices, "by": by,
	}, &out)
}

// AnswerText answers a free-text question with typed text.
func (c *Client) AnswerText(ctx context.Context, id, sessionID string, version int, text, by string) (requests.Request, error) {
	var out requests.Request
	return out, c.do(ctx, http.MethodPost, "/v1/requests/"+id+"/answer", map[string]any{
		"session_id": sessionID, "version": version, "text": text, "by": by,
	}, &out)
}

func (c *Client) Update(ctx context.Context, id, sessionID, question string, choices []string) (requests.Request, error) {
	var out requests.Request
	return out, c.do(ctx, http.MethodPatch, "/v1/requests/"+id, map[string]any{
		"session_id": sessionID, "question": question, "choices": choices,
	}, &out)
}

func (c *Client) Cancel(ctx context.Context, id, sessionID string) (requests.Request, error) {
	var out requests.Request
	return out, c.do(ctx, http.MethodPost, "/v1/requests/"+id+"/cancel", map[string]any{"session_id": sessionID}, &out)
}

func (c *Client) Status(ctx context.Context, sessionID, agent, state, text string) error {
	return c.do(ctx, http.MethodPost, "/v1/status", map[string]any{
		"session_id": sessionID, "agent": agent, "state": state, "text": text,
	}, nil)
}

func (c *Client) Health(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	return out, c.do(ctx, http.MethodGet, "/v1/health", nil, &out)
}

// LoginPath asks the companion for a one-time setup-page sign-in path.
func (c *Client) LoginPath(ctx context.Context) (string, error) {
	var out struct {
		Path string `json:"path"`
	}
	err := c.do(ctx, http.MethodPost, "/v1/ui/login-code", nil, &out)
	return out.Path, err
}

// BadgeStatus reports pairings and the USB badge's saved link config.
func (c *Client) BadgeStatus(ctx context.Context) (pairing.Status, error) {
	var out pairing.Status
	return out, c.do(ctx, http.MethodGet, "/v1/badge", nil, &out)
}

// Pair keys the USB badge for Wi-Fi and/or Bluetooth.
func (c *Client) Pair(ctx context.Context, r pairing.Request) (pairing.Pairing, error) {
	var out pairing.Pairing
	return out, c.do(ctx, http.MethodPost, "/v1/badge/pair", r, &out)
}

// Unpair forgets a badge; an empty id means the one on USB.
func (c *Client) Unpair(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/badge/pair?id="+url.QueryEscape(id), nil, nil)
}

// Stop asks the companion to exit.
func (c *Client) Stop(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/stop", nil, nil)
}

// InstallBadgeApp puts Maple Badger in the badge menu.
func (c *Client) InstallBadgeApp(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/badge/install", nil, nil)
}
