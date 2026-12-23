package rclone

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mankvis/octobackup/internal/target"
)

func TestObscureRevealAndUpstreamVectors(t *testing.T) {
	// Known test vectors from upstream rclone fs/config/obscure/obscure_test.go.
	for _, tc := range []struct {
		obscured string
		want     string
	}{
		{"YWFhYWFhYWFhYWFhYWFhYQ", ""},
		{"YWFhYWFhYWFhYWFhYWFhYXMaGgIlEQ", "potato"},
		{"YmJiYmJiYmJiYmJiYmJiYp3gcEWbAw", "potato"},
	} {
		got, err := Reveal(tc.obscured)
		if err != nil || got != tc.want {
			t.Fatalf("Reveal(%q) = (%q, %v), want (%q, nil)", tc.obscured, got, err, tc.want)
		}
	}

	for _, plain := range []string{"", "password with spaces", "p@ss/w0rd!#中文"} {
		a, err := Obscure(plain)
		if err != nil {
			t.Fatal(err)
		}
		if strings.ContainsAny(a, "+/=") {
			t.Fatalf("not raw base64url: %q", a)
		}
		b, err := Obscure(plain)
		if err != nil {
			t.Fatal(err)
		}
		if a == b {
			t.Fatalf("expected distinct random IVs for %q", plain)
		}
		back, err := Reveal(a)
		if err != nil || back != plain {
			t.Fatalf("round-trip failed: got (%q, %v), want %q", back, err, plain)
		}
	}
}

func TestManagedTargetEnvProbeAndPathTraversal(t *testing.T) {
	data := t.TempDir()
	envFile := filepath.Join(data, "env")
	argsFile := filepath.Join(data, "args")
	t.Setenv("ENV_OUT", envFile)
	t.Setenv("ARGS_OUT", argsFile)
	t.Setenv("RCLONE_CONFIG_OCTO_TYPE", "evil")
	binary := filepath.Join(data, "rclone")
	script := `#!/bin/sh
env | grep '^RCLONE_CONFIG_OCTO_' | sort > "$ENV_OUT"
printf '%s\n' "$@" > "$ARGS_OUT"
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	// 1. S3 probe targets octo:<bucket> and keeps secrets out of CLI args.
	s3Target, err := NewManaged(Options{
		ID: "r2", Provider: "s3", Bucket: "my-bucket", RemotePath: "/octobackup",
		Endpoint: "https://acct.r2.cloudflarestorage.com", Region: "auto",
		AccessKey: "AKIA_TEST", Token: "S3_SUPER_SECRET", Binary: binary,
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := s3Target.Probe(context.Background())
	if err != nil || !res.OK {
		t.Fatalf("s3 probe failed: %+v %v", res, err)
	}
	argsRaw, _ := os.ReadFile(argsFile)
	if strings.Contains(string(argsRaw), "S3_SUPER_SECRET") {
		t.Fatalf("secret leaked in args: %s", argsRaw)
	}
	if !strings.Contains(string(argsRaw), "octo:my-bucket") || !strings.Contains(string(argsRaw), "--config="+os.DevNull) {
		t.Fatalf("unexpected s3 probe args: %s", argsRaw)
	}
	envRaw, _ := os.ReadFile(envFile)
	for _, want := range []string{"RCLONE_CONFIG_OCTO_TYPE=s3", "RCLONE_CONFIG_OCTO_PROVIDER=Cloudflare", "RCLONE_CONFIG_OCTO_SECRET_ACCESS_KEY=S3_SUPER_SECRET"} {
		if !strings.Contains(string(envRaw), want) {
			t.Fatalf("missing %q in env:\n%s", want, envRaw)
		}
	}

	// 2. WebDAV obscures password with upstream-compatible AES-256-CTR.
	davTarget, err := NewManaged(Options{
		ID: "nas", Provider: "webdav", Endpoint: "https://nas.local/dav",
		Username: "alice", Password: "dav secret pass", RemotePath: "/git", Binary: binary,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := davTarget.Probe(context.Background()); err != nil {
		t.Fatal(err)
	}
	envRaw, _ = os.ReadFile(envFile)
	var passLine string
	for _, line := range strings.Split(string(envRaw), "\n") {
		if strings.HasPrefix(line, "RCLONE_CONFIG_OCTO_PASS=") {
			passLine = strings.TrimPrefix(line, "RCLONE_CONFIG_OCTO_PASS=")
		}
	}
	if revealed, err := Reveal(passLine); err != nil || revealed != "dav secret pass" {
		t.Fatalf("webdav pass obscure mismatch: %q -> (%q, %v)", passLine, revealed, err)
	}

	// 3. Path traversal in batch.Repositories or batch.Archived must be rejected.
	if _, err := s3Target.Sync(context.Background(), target.Batch{
		DataDir:      data,
		Repositories: []target.Repository{{LocalPath: "github.com/../../etc/passwd.git"}},
	}); err == nil {
		t.Fatal("expected traversal path to be rejected")
	}

	// 4. Reject unknown provider or unsafe extra_flags in NewManaged.
	if _, err := NewManaged(Options{ID: "bad", Provider: "ftp"}); err == nil {
		t.Fatal("expected unknown provider error")
	}
	if _, err := NewManaged(Options{ID: "bad2", Provider: "s3", Bucket: "b", ExtraFlags: []string{"--config=/tmp/evil"}}); err == nil {
		t.Fatal("expected unsafe extra_flags error")
	}
}

func makeRepo(t *testing.T, root, local string) {
	t.Helper()
	dir := filepath.Join(root, "repos", filepath.FromSlash(local))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "--bare", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
}

func TestRcloneSafetyAndArguments(t *testing.T) {
	data := t.TempDir()
	argsFile, filtersFile := filepath.Join(data, "args"), filepath.Join(data, "filters")
	t.Setenv("ARGS_FILE", argsFile)
	t.Setenv("FILTERS_FILE", filtersFile)
	t.Setenv("RCLONE_DELETE_EXCLUDED", "true")
	t.Setenv("RCLONE_CONFIG", "fixture.conf")
	binary := filepath.Join(data, "rclone")
	script := `#!/bin/sh
[ -z "$RCLONE_DELETE_EXCLUDED" ] && [ "$RCLONE_CONFIG" = fixture.conf ] || exit 8
printf '%s\n' "$@" > "$ARGS_FILE"
cat > "$FILTERS_FILE"
`
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	local, wiki := "github.com/alice/project.git", "github.com/alice/project.wiki.git"
	makeRepo(t, data, local)
	makeRepo(t, data, wiki)
	makeRepo(t, data, "github.com/alice/unrouted.git")
	batch := target.Batch{DataDir: data, RunID: "20261220-120000-abcdef", LastSuccessCount: 3,
		Repositories: []target.Repository{{LocalPath: local, WikiPath: wiki}, {LocalPath: "github.com/alice/missing.git"}},
		Archived:     []string{"github.com/alice/orphan.git", "github.com/alice/unrouted.git"}}
	opts := Options{ID: "cloud", Mode: "sync", Remote: "remote:bucket/repos", BackupDir: "remote:bucket/archives", ExtraFlags: []string{"--checksum", "--transfers", "4"}, Binary: binary}
	dest, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := dest.Sync(context.Background(), batch); err == nil || !strings.Contains(err.Error(), "circuit breaker") {
		t.Fatal(err)
	}
	if _, err := os.Stat(argsFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rclone launched below threshold")
	}
	batch.LastSuccessCount = 2
	if n, err := dest.Sync(context.Background(), batch); err != nil || n != 1 {
		t.Fatalf("sync at threshold: %d %v", n, err)
	}
	args, _ := os.ReadFile(argsFile)
	want := fmt.Sprintf("sync\n--backup-dir\nremote:bucket/archives/%s\n--filter-from\n-\n--checksum\n--transfers=4\n--\n%s\nremote:bucket/repos\n", batch.RunID, filepath.Join(data, "repos"))
	if string(args) != want {
		t.Fatalf("arguments %q want %q", args, want)
	}
	filters, _ := os.ReadFile(filtersFile)
	for _, name := range []string{local, wiki, "github.com/alice/orphan.git"} {
		if !strings.Contains(string(filters), "+ /"+name+"/**\n") {
			t.Errorf("missing %s: %s", name, filters)
		}
	}
	if strings.Contains(string(filters), "unrouted") || strings.Contains(string(filters), "missing") || !strings.HasSuffix(string(filters), "- /**\n") {
		t.Fatalf("filters: %s", filters)
	}
	if _, err := dest.Sync(context.Background(), target.Batch{DataDir: data}); err == nil || !strings.Contains(err.Error(), "0 valid") {
		t.Fatal(err)
	}
	opts.Mode, opts.BackupDir = "", ""
	copyDest, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := copyDest.Sync(context.Background(), batch); err != nil {
		t.Fatal(err)
	}
	args, _ = os.ReadFile(argsFile)
	filters, _ = os.ReadFile(filtersFile)
	if !strings.HasPrefix(string(args), "copy\n") || strings.Contains(string(args), "backup-dir") || strings.Contains(string(filters), "orphan") {
		t.Fatalf("copy: %s\n%s", args, filters)
	}
}

func TestRcloneFailureSummaryRedactsSecrets(t *testing.T) {
	data := t.TempDir()
	local := "example.test/alice/project.git"
	makeRepo(t, data, local)
	binary := filepath.Join(data, "rclone")
	stderr := "upload failed for https://alice:URL_USER_SECRET@storage.example; Authorization: Bearer AUTH_SECRET; Bearer STANDALONE_SECRET; token=TOKEN_SECRET password=PASSWORD_SECRET client=CLIENT_SECRET access=ACCESS_SECRET\n"
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nprintf '%s' '"+stderr+"' >&2\nexit 7\n"), 0700); err != nil {
		t.Fatal(err)
	}
	dest, err := New(Options{
		Remote: "r:current", Binary: binary, Token: "TOKEN_SECRET", Password: "PASSWORD_SECRET",
		ClientSecret: "CLIENT_SECRET", AccessKey: "ACCESS_SECRET",
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = dest.Sync(context.Background(), target.Batch{DataDir: data, Repositories: []target.Repository{{LocalPath: local}}})
	if err == nil {
		t.Fatal("expected rclone failure")
	}
	message := err.Error()
	for _, secret := range []string{"TOKEN_SECRET", "PASSWORD_SECRET", "CLIENT_SECRET", "ACCESS_SECRET", "URL_USER_SECRET", "AUTH_SECRET", "STANDALONE_SECRET"} {
		if strings.Contains(message, secret) {
			t.Fatalf("error leaked %s: %s", secret, message)
		}
	}
	for _, safe := range []string{"rclone copy failed (exit 7)", "upload failed", "Authorization: [REDACTED]", "Bearer [REDACTED]", "https://[REDACTED]@storage.example"} {
		if !strings.Contains(message, safe) {
			t.Errorf("summary missing %q: %s", safe, message)
		}
	}

	// Verify OAuth JSON inner fields, query parameters, and refresh-token headers are redacted.
	oauthJSON := `{"access_token":"OAUTH_ACCESS_VAL","refresh_token":"OAUTH_REFRESH_VAL","token_type":"Bearer"}`
	oauthStderr := `graph error https://api.example/v1?access_token=QUERY_ACCESS&refresh_token=QUERY_REFRESH {"refresh_token":"JSON_REFRESH_VAL"} Refresh-Token: HDR_REFRESH_VAL raw OAUTH_ACCESS_VAL OAUTH_REFRESH_VAL`
	got := diagnosticSummary([]byte(oauthStderr), Options{Token: oauthJSON})
	for _, secret := range []string{"OAUTH_ACCESS_VAL", "OAUTH_REFRESH_VAL", "QUERY_ACCESS", "QUERY_REFRESH", "JSON_REFRESH_VAL", "HDR_REFRESH_VAL"} {
		if strings.Contains(got, secret) {
			t.Fatalf("OAuth diagnosticSummary leaked %s: %s", secret, got)
		}
	}
}

func TestRcloneValidationTimeoutAndRedaction(t *testing.T) {
	for _, validFlags := range [][]string{{"--tpslimit=0.5"}, {"--tpslimit", "2.5"}, {"--retries=0"}, {"--low-level-retries=0"}, {"--bwlimit=10M"}} {
		if err := Validate("copy", "remote:current", "", validFlags); err != nil {
			t.Errorf("valid flags %v rejected: %v", validFlags, err)
		}
	}
	for _, flags := range [][]string{{"--backup-dir=a"}, {"--delete-excluded"}, {"--filter-from=secret"}, {"--checksum;touch /tmp/test"}, {"--transfers", "--config=unexpected"}, {"--log-file=secret"}, {"--checksum=DO_NOT_ECHO"}, {"--tpslimit=0"}, {"--"}} {
		if err := Validate("sync", "remote:current", "remote:archive", flags); err == nil || strings.Contains(err.Error(), "DO_NOT_ECHO") {
			t.Errorf("flags %v: %v", flags, err)
		}
	}
	for _, addr := range []string{"remote:current/nested", "remote:", "other:archive", "remote:current", "remote:../../outside"} {
		if err := Validate("sync", "remote:current", addr, nil); err == nil {
			t.Errorf("accepted backup_dir %s", addr)
		}
	}
	data := t.TempDir()
	local := "example.test/alice/project.git"
	makeRepo(t, data, local)
	binary := filepath.Join(data, "rclone")
	batch := target.Batch{DataDir: data, Repositories: []target.Repository{{LocalPath: local}}}
	for _, tc := range []struct {
		script   string
		timeout  time.Duration
		deadline bool
	}{
		{"exit 7", time.Second, false},
		{"sleep 10", 150 * time.Millisecond, true},
	} {
		if err := os.WriteFile(binary, []byte("#!/bin/sh\n"+tc.script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		dest, err := New(Options{Remote: "r:current", Binary: binary, Timeout: tc.timeout})
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = dest.Sync(context.Background(), batch)
		if err == nil || errors.Is(err, context.DeadlineExceeded) != tc.deadline || strings.Contains(err.Error(), "DO_NOT_ECHO") || (err != nil && !tc.deadline && err.Error() != "rclone copy failed (exit 7)") || time.Since(start) > 3*time.Second {
			t.Fatalf("unexpected process error: %v", err)
		}
	}
}
