package config

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://localhost/test")

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !c.IsDev() || c.GitHubEnabled() {
		t.Fatalf("unexpected defaults: env=%q github=%v", c.Env, c.GitHubEnabled())
	}
	if c.MaxCodeKiB != 64 {
		t.Fatalf("MaxCodeKiB = %d, want 64", c.MaxCodeKiB)
	}
	if c.JudgeSubmitCooldownSeconds != 5 || c.JudgeMaxActiveSubmissions != 3 {
		t.Fatalf("judge limits = (%d, %d), want (5, 3)", c.JudgeSubmitCooldownSeconds, c.JudgeMaxActiveSubmissions)
	}
}

func TestLoadRejectsHalfGitHubConfig(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("GITHUB_CLIENT_ID", "abc")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error when only the client ID is set")
	}
}

func TestLoadRequiresDatabaseURL(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error when DATABASE_URL is missing")
	}
}

func TestLoadGoogleDomains(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("GOOGLE_CLIENT_ID", "id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "secret")
	t.Setenv("GOOGLE_ALLOWED_DOMAINS", " VITstudent.ac.in, ,vit.ac.in ")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"vitstudent.ac.in", "vit.ac.in"}
	if !slices.Equal(c.GoogleAllowedDomains, want) {
		t.Fatalf("domains = %q, want %q", c.GoogleAllowedDomains, want)
	}
}

func TestLoadGoogleNeedsDomains(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("GOOGLE_CLIENT_ID", "id")
	t.Setenv("GOOGLE_CLIENT_SECRET", "secret")
	t.Setenv("GOOGLE_ALLOWED_DOMAINS", " , ")
	if _, err := Load(); err == nil {
		t.Fatal("expected an error when Google is on but no domains are allowed")
	}
}

func TestTrailingSlashTrimmed(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://x")
	t.Setenv("PUBLIC_API_URL", "http://localhost:8080/")
	t.Setenv("WEB_ORIGIN", "http://localhost:3000//")

	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.PublicAPIURL != "http://localhost:8080" || c.WebOrigin != "http://localhost:3000" {
		t.Fatalf("not trimmed: api=%q web=%q", c.PublicAPIURL, c.WebOrigin)
	}
}

func TestLoadSubmissionLimits(t *testing.T) {
	clearEnv(t)
	t.Setenv("DATABASE_URL", "postgres://localhost/test")
	t.Setenv("JUDGE_SUBMIT_COOLDOWN_S", "2")
	t.Setenv("JUDGE_MAX_ACTIVE_SUBMISSIONS", "7")
	c, err := Load()
	if err != nil || c.JudgeSubmitCooldownSeconds != 2 || c.JudgeMaxActiveSubmissions != 7 {
		t.Fatalf("judge limits = (%d, %d), err %v", c.JudgeSubmitCooldownSeconds, c.JudgeMaxActiveSubmissions, err)
	}

	t.Setenv("JUDGE_SUBMIT_COOLDOWN_S", "9223372037")
	t.Setenv("JUDGE_MAX_ACTIVE_SUBMISSIONS", "0")
	_, err = Load()
	if err == nil || !strings.Contains(err.Error(), "JUDGE_SUBMIT_COOLDOWN_S") ||
		!strings.Contains(err.Error(), "JUDGE_MAX_ACTIVE_SUBMISSIONS") {
		t.Fatalf("wanted errors for both limits, got %v", err)
	}
}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"VALENCE_ENV", "DEV_LOGIN", "DATABASE_URL", "PUBLIC_API_URL", "WEB_ORIGIN", "MAX_CODE_KIB",
		"JUDGE_SUBMIT_COOLDOWN_S", "JUDGE_MAX_ACTIVE_SUBMISSIONS",
		"GITHUB_CLIENT_ID", "GITHUB_CLIENT_SECRET",
		"GOOGLE_CLIENT_ID", "GOOGLE_CLIENT_SECRET", "GOOGLE_ALLOWED_DOMAINS",
	} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}
