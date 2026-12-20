// Package runner is what runs inside a step's pod: it starts the step's
// command, hides secret values in what it prints, and hands the outputs the
// step wrote to the controller.
package runner

import (
	"bytes"
	"io"
	"slices"
	"sync"
	"time"
)

// Masked replaces every secret with this.
const Masked = "****"

// minSecret is the shortest value worth hiding: masking "1" or "true" would
// garble the logs without protecting anything.
const minSecret = 3

// Masker writes to W with every secret replaced. It holds back any trailing
// text that could be the start of a secret, until it knows, so a secret split
// across two writes is still hidden.
type Masker struct {
	W       io.Writer
	secrets [][]byte

	mu      sync.Mutex
	pending []byte
}

// NewMasker hides the given values, longest first so a secret that contains
// another is hidden whole.
func NewMasker(w io.Writer, values []string) *Masker {
	m := &Masker{W: w}
	seen := map[string]bool{}
	for _, v := range values {
		if len(v) >= minSecret && !seen[v] {
			seen[v] = true
			m.secrets = append(m.secrets, []byte(v))
		}
	}
	slices.SortFunc(m.secrets, func(a, b []byte) int { return len(b) - len(a) })
	return m
}

// Write masks and writes what is safe to write now.
func (m *Masker) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.secrets) == 0 {
		return m.W.Write(p)
	}
	m.pending = append(m.pending, p...)
	if err := m.flush(false); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Flush writes everything held back.
func (m *Masker) Flush() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.flush(true)
}

// FlushEvery writes held-back text when nothing new came for a while, so a
// prompt without a newline still shows up, until stop is closed.
func (m *Masker) FlushEvery(d time.Duration, stop <-chan struct{}) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			m.mu.Lock()
			_ = m.flush(false)
			m.mu.Unlock()
		}
	}
}

func (m *Masker) flush(all bool) error {
	out, rest := m.mask(m.pending, all)
	m.pending = append(m.pending[:0], rest...)
	if len(out) == 0 {
		return nil
	}
	_, err := m.W.Write(out)
	return err
}

// mask replaces the secrets in b and splits it into what can be written and
// what must wait: a tail that is the beginning of some secret.
func (m *Masker) mask(b []byte, all bool) (out, rest []byte) {
	var buf bytes.Buffer
	i := 0
	for i < len(b) {
		if !all && m.couldStart(b[i:]) {
			return buf.Bytes(), b[i:]
		}
		matched := false
		for _, s := range m.secrets {
			if bytes.HasPrefix(b[i:], s) {
				buf.WriteString(Masked)
				i += len(s)
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		buf.WriteByte(b[i])
		i++
	}
	return buf.Bytes(), nil
}

// couldStart reports whether b is a proper beginning of some secret: more
// input could complete it.
func (m *Masker) couldStart(b []byte) bool {
	for _, s := range m.secrets {
		if len(b) < len(s) && bytes.HasPrefix(s, b) {
			return true
		}
	}
	return false
}
