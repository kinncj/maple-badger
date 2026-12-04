package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kinncj/maple-badger/app/companion/core/badge"
	"github.com/kinncj/maple-badger/app/companion/core/pairing"
	"github.com/kinncj/maple-badger/app/companion/core/requests"
)

type fakeBadge struct {
	got pairing.Request
	err error
}

func (f *fakeBadge) Status(context.Context) pairing.Status {
	return pairing.Status{Pairings: []pairing.Pairing{}}
}
func (f *fakeBadge) Pair(_ context.Context, r pairing.Request) (pairing.Pairing, error) {
	f.got = r
	return pairing.Pairing{ID: "ab12", WiFi: r.WiFi, BLE: r.BLE}, f.err
}
func (f *fakeBadge) Unpair(context.Context, string) error { return f.err }
func (f *fakeBadge) InstallApp(context.Context) error     { return f.err }

func badgeServer(t *testing.T, b BadgeSetup) *Client {
	t.Helper()
	srv := httptest.NewServer((&Server{Store: requests.NewStore(nil), Token: "t", Setup: Setup{Badge: b}}).Handler())
	t.Cleanup(srv.Close)
	return &Client{BaseURL: srv.URL, Token: "t"}
}

func TestBadgePairPassesRequestAndMapsErrors(t *testing.T) {
	f := &fakeBadge{}
	c := badgeServer(t, f)
	ctx := context.Background()
	p, err := c.Pair(ctx, pairing.Request{WiFi: true, SSID: "home", Password: "pw"})
	if err != nil || p.ID != "ab12" || !p.WiFi || f.got.Password != "pw" {
		t.Fatalf("pair = %+v, %v; got %+v", p, err, f.got)
	}
	for _, tc := range []struct {
		err  error
		code int
	}{
		{badge.ErrNoUSB, http.StatusConflict},
		{pairing.ErrNoNetwork, http.StatusUnprocessableEntity},
		{badge.ErrNoVolume, http.StatusGatewayTimeout},
		{errors.New("serial gone"), http.StatusBadGateway},
	} {
		f.err = tc.err
		var ae *APIError
		if _, err := c.Pair(ctx, pairing.Request{BLE: true}); !errors.As(err, &ae) || ae.Status != tc.code {
			t.Errorf("%v: got %v, want %d", tc.err, err, tc.code)
		}
	}
}

func TestBadgePairRejectsUnknownFields(t *testing.T) {
	c := badgeServer(t, &fakeBadge{})
	req, _ := http.NewRequest(http.MethodPost, c.BaseURL+"/v1/badge/pair", strings.NewReader(`{"ble":true,"key":"x"}`))
	req.Header.Set("Authorization", "Bearer t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

func TestBadgeEndpointsDisabledWithoutSetup(t *testing.T) {
	c := badgeServer(t, nil)
	var ae *APIError
	if _, err := c.BadgeStatus(context.Background()); !errors.As(err, &ae) || ae.Status != http.StatusNotImplemented {
		t.Fatalf("got %v", err)
	}
}
