package runner

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMaskerHidesSecretsSplitAcrossWrites(t *testing.T) {
	var out bytes.Buffer
	m := NewMasker(&out, []string{"hunter2", "hunter2-long", "ab", ""})
	for _, chunk := range []string{"pass=hun", "ter2 and hunter2-lo", "ng; ab; hunt", "ing\n"} {
		_, _ = m.Write([]byte(chunk))
	}
	_ = m.Flush()
	want := "pass=**** and ****; ab; hunting\n"
	if out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestMaskerHoldsBackOnlyWhatCouldBeASecret(t *testing.T) {
	var out bytes.Buffer
	m := NewMasker(&out, []string{"s3cret"})
	_, _ = m.Write([]byte("waiting... s3c"))
	if out.String() != "waiting... " {
		t.Errorf("written early: %q", out.String())
	}
	_, _ = m.Write([]byte("ond"))
	if out.String() != "waiting... s3cond" {
		t.Errorf("not a secret after all: %q", out.String())
	}
}

func TestReadOutputs(t *testing.T) {
	in := "# comment\nversion=1.2.3\nfile = /tmp/x=y\nbad key=1\npassword=hunter2!\n\nversion=1.2.4\n"
	m := ReadOutputs(strings.NewReader(in), []string{"hunter2"})
	if m.Outputs["version"] != "1.2.4" || m.Outputs["file"] != " /tmp/x=y" || m.Outputs["password"] != "****!" {
		t.Errorf("outputs = %v", m.Outputs)
	}
	if !strings.Contains(m.Dropped, "1 outputs left out") {
		t.Errorf("dropped = %q", m.Dropped)
	}
	var many strings.Builder
	for i := range 50 {
		many.WriteString("k" + strings.Repeat("x", i%3) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "=" + strings.Repeat("v", 200) + "\n")
	}
	m = ReadOutputs(strings.NewReader(many.String()), nil)
	b := len(m.Dropped)
	if b == 0 || len(m.Outputs) == 0 {
		t.Errorf("a large file should be cut, got %d outputs", len(m.Outputs))
	}
}

// TestExec runs the real binary flow through the test binary itself.
func TestExec(t *testing.T) {
	if os.Getenv("TF_EXEC_CHILD") == "1" {
		os.Exit(Exec(os.Args[len(os.Args)-3:]))
	}
	dir := t.TempDir()
	outputs := filepath.Join(dir, "outputs")
	cmd := exec.Command(os.Args[0], "-test.run=TestExec", "--", "sh", "-c",
		`echo "token is $SECRET_TOKEN"; echo "n=42" >> "$TF_OUTPUTS"; exit 3`)
	cmd.Env = append(os.Environ(), "TF_EXEC_CHILD=1", "SECRET_TOKEN=abc123xyz", "TF_MASK=SECRET_TOKEN,MISSING", "TF_OUTPUTS="+outputs)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 3 {
		t.Fatalf("exit = %v", err)
	}
	if !strings.Contains(out.String(), "token is ****") || strings.Contains(out.String(), "abc123xyz") {
		t.Errorf("output = %q", out.String())
	}
	msg := ReadOutputs(strings.NewReader(mustRead(t, outputs)), nil)
	if msg.Outputs["n"] != "42" {
		t.Errorf("outputs = %v", msg.Outputs)
	}
}

func mustRead(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseMessage(t *testing.T) {
	if m := ParseMessage(`{"outputs":{"a":"b"}}`); m.Outputs["a"] != "b" {
		t.Error(m)
	}
	if m := ParseMessage("plain text a container left"); m.Outputs != nil {
		t.Error(m)
	}
}
