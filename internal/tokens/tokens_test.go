package tokens

import (
	"strings"
	"testing"
)

func TestAPITokenRoundTrip(t *testing.T) {
	tok, id := NewAPIToken()
	if !strings.HasPrefix(tok, Prefix) {
		t.Fatalf("token %q", tok)
	}
	got, err := ParseAPIToken(tok)
	if err != nil || got != id {
		t.Fatalf("ParseAPIToken = %q, %v; want %q", got, err, id)
	}
	other, _ := NewAPIToken()
	if other == tok {
		t.Error("two tokens are the same")
	}
}

func TestParseRejectsOtherStrings(t *testing.T) {
	for _, s := range []string{"", "tft_", "tft_abc_def", "ghp_123", "tft_ZZZZZZZZZZZZ_" + strings.Repeat("a", 48)} {
		if _, err := ParseAPIToken(s); err == nil {
			t.Errorf("%q parsed", s)
		}
	}
}

func TestHashAndMatch(t *testing.T) {
	h := Hash("s3cret")
	if !strings.HasPrefix(h, HashPrefix) || len(h) != len(HashPrefix)+64 {
		t.Fatalf("hash %q", h)
	}
	if !Matches("s3cret", h) || Matches("other", h) || Matches("", Hash("")) || Matches("s3cret", "plain") {
		t.Error("Matches is wrong")
	}
}
