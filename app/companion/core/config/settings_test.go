package config

import (
	"errors"
	"testing"
)

func TestSaveKeepsRunOverridesOutOfTheFile(t *testing.T) {
	dir := t.TempDir()
	st, err := LoadSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	st.Override(func(s *Settings) { s.HerdrEnabled = false })
	s := st.Saved()
	s.WiFiEnabled = true
	if err := st.Save(s); err != nil {
		t.Fatal(err)
	}
	if live := st.Get(); live.HerdrEnabled || !live.WiFiEnabled {
		t.Fatalf("live settings lost a change: %+v", live)
	}
	again, err := LoadSettings(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Get(); !got.HerdrEnabled || !got.WiFiEnabled {
		t.Fatalf("saved file %+v, want herdr on (override not saved) and wifi on", got)
	}
}

func TestSettingsLightsValidation(t *testing.T) {
	s := DefaultSettings()
	if s.Lights != LightsAll {
		t.Fatalf("default lights = %q", s.Lights)
	}
	s.Lights = "rainbow"
	if err := s.Validate(); !errors.Is(err, ErrInvalidSettings) {
		t.Fatalf("Validate(rainbow) = %v", err)
	}
}
