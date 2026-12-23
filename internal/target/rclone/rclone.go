// Package rclone copies routed bare repositories to an rclone remote.
package rclone

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/Mankvis/octobackup/internal/gitcmd"
	"github.com/Mankvis/octobackup/internal/source"
	"github.com/Mankvis/octobackup/internal/target"
)

type Options struct {
	ID, Mode, Remote, BackupDir, Binary                                                                          string
	ExtraFlags                                                                                                   []string
	Timeout                                                                                                      time.Duration
	Managed                                                                                                      bool
	Provider, Token, ClientID, ClientSecret, Endpoint, Region, AccessKey, Username, Password, Bucket, RemotePath string
}

type Target struct{ opts Options }

var remoteName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]*$`)
var number = regexp.MustCompile(`^[1-9][0-9]*$`)
var nonNegativeInt = regexp.MustCompile(`^(?:0|[1-9][0-9]*)$`)
var positiveFloat = regexp.MustCompile(`^(?:[1-9][0-9]*(?:\.[0-9]+)?|0\.[0-9]*[1-9][0-9]*)$`)
var bandwidth = regexp.MustCompile(`^[1-9][0-9]*(\.[0-9]+)?[kKMGTPE]?$`)
var ansiEscape = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
var authorizationValue = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*)(?:(?:bearer|basic)\s+)?[^\s,;]+`)
var bearerValue = regexp.MustCompile(`(?i)\b(bearer\s+)[^\s,;]+`)
var urlUserInfo = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s:@]+(?::[^/@\s]*)?@`)
var querySecretParam = regexp.MustCompile(`(?i)([?&](?:access_token|refresh_token|id_token|client_secret|token|password|sig|signature)=)[^&\s"'<>]+`)
var jsonSecretField = regexp.MustCompile(`(?i)("(?:access_token|refresh_token|id_token|client_secret|password)"\s*:\s*")[^"]+(")`)
var headerSecretValue = regexp.MustCompile(`(?i)\b((?:refresh[-_]?token|x-amz-security-token|client[-_]?secret)\s*[:=]\s*)[^\s,;"]+`)

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if b.limit <= 0 {
		return n, nil
	}
	if len(p) >= b.limit {
		b.Buffer.Reset()
		_, _ = b.Buffer.Write(p[len(p)-b.limit:])
		return n, nil
	}
	if overflow := b.Len() + len(p) - b.limit; overflow > 0 {
		current := b.Bytes()
		b.Buffer.Reset()
		_, _ = b.Buffer.Write(current[overflow:])
	}
	_, _ = b.Buffer.Write(p)
	return n, nil
}

func diagnosticSummary(stderr []byte, opts Options) string {
	message := strings.ToValidUTF8(string(stderr), "�")
	secrets := []string{opts.Token, opts.Password, opts.ClientSecret, opts.AccessKey}
	if strings.HasPrefix(strings.TrimSpace(opts.Token), "{") {
		var parsed map[string]any
		if json.Unmarshal([]byte(opts.Token), &parsed) == nil {
			for _, k := range []string{"access_token", "refresh_token", "id_token", "token", "secret", "password"} {
				if v, ok := parsed[k].(string); ok && strings.TrimSpace(v) != "" {
					secrets = append(secrets, v)
				}
			}
		}
	}
	var replacements []string
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		replacements = append(replacements, secret, "[REDACTED]", url.QueryEscape(secret), "[REDACTED]", url.PathEscape(secret), "[REDACTED]")
	}
	if len(replacements) > 0 {
		message = strings.NewReplacer(replacements...).Replace(message)
	}
	message = authorizationValue.ReplaceAllString(message, `${1}[REDACTED]`)
	message = bearerValue.ReplaceAllString(message, `${1}[REDACTED]`)
	message = querySecretParam.ReplaceAllString(message, `${1}[REDACTED]`)
	message = jsonSecretField.ReplaceAllString(message, `${1}[REDACTED]${2}`)
	message = headerSecretValue.ReplaceAllString(message, `${1}[REDACTED]`)
	message = urlUserInfo.ReplaceAllString(message, `${1}[REDACTED]@`)
	message = ansiEscape.ReplaceAllString(message, "")

	var lines []string
	for _, line := range strings.Split(message, "\n") {
		line = strings.TrimSpace(line)
		var clean strings.Builder
		for _, char := range line {
			if unicode.IsPrint(char) || char == '\t' {
				clean.WriteRune(char)
			}
		}
		line = strings.Join(strings.Fields(clean.String()), " ")
		if line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	line := lines[len(lines)-1]
	if len(line) > 240 {
		line = line[:240]
	}
	return line
}

func remotePath(raw string) (string, string, bool) {
	name, dir, ok := strings.Cut(raw, ":")
	if !ok || !remoteName.MatchString(name) || strings.ContainsAny(dir, ":@\\?#") || strings.ContainsFunc(dir, func(r rune) bool { return r < 32 || r == 127 }) {
		return "", "", false
	}
	for _, part := range strings.Split(dir, "/") {
		if part == ".." || part == "." {
			return "", "", false
		}
	}
	return name, path.Clean("/" + dir), true
}

func Validate(mode, remote, backupDir string, flags []string) error {
	if mode != "copy" && mode != "sync" {
		return errors.New("rclone mode must be copy or sync")
	}
	name, dir, ok := remotePath(remote)
	if !ok {
		return errors.New("rclone remote must use a named remote and a credential-free path")
	}
	if mode == "sync" && backupDir == "" {
		return errors.New("rclone sync requires backup_dir")
	}
	if backupDir != "" {
		backupName, backup, valid := remotePath(backupDir)
		if !valid || backupName != name || dir == "/" || backup == "/" || strings.EqualFold(backup, dir) ||
			strings.HasPrefix(strings.ToLower(backup), strings.ToLower(dir)+"/") || strings.HasPrefix(strings.ToLower(dir), strings.ToLower(backup)+"/") {
			return errors.New("rclone backup_dir must be on the same remote and must not overlap the destination")
		}
	}
	_, err := safeFlags(flags)
	return err
}

// Only transfer tuning options are accepted. Filters and deletion policy belong to the runner.
func safeFlags(flags []string) ([]string, error) {
	var normalized []string
	for i := 0; i < len(flags); i++ {
		name, value, hasValue := strings.Cut(flags[i], "=")
		var valid *regexp.Regexp
		switch name {
		case "--checksum", "--size-only", "--fast-list":
			if !hasValue || value == "true" || value == "false" {
				normalized = append(normalized, flags[i])
				continue
			}
		case "--transfers", "--checkers", "--multi-thread-streams":
			valid = number
		case "--retries", "--low-level-retries":
			valid = nonNegativeInt
		case "--tpslimit":
			valid = positiveFloat
		case "--bwlimit":
			valid = bandwidth
		}
		if valid != nil {
			if !hasValue && i+1 < len(flags) {
				i++
				value = flags[i]
			}
			if valid.MatchString(value) {
				normalized = append(normalized, name+"="+value)
				continue
			}
		}
		return nil, errors.New("rclone extra_flags contains an unsupported or unsafe option")
	}
	return normalized, nil
}

// ValidateFlags validates the constrained transfer tuning flags accepted by managed targets.
func ValidateFlags(flags []string) ([]string, error) { return safeFlags(flags) }

func New(opts Options) (*Target, error) {
	if opts.Mode == "" {
		opts.Mode = "copy"
	}
	if err := Validate(opts.Mode, opts.Remote, opts.BackupDir, opts.ExtraFlags); err != nil {
		return nil, err
	}
	opts.ExtraFlags, _ = safeFlags(opts.ExtraFlags)
	if opts.Binary == "" {
		opts.Binary = "rclone"
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Minute
	}
	return &Target{opts: opts}, nil
}

// cryptKey matches upstream rclone fs/config/obscure/obscure.go verbatim.
var obscureKey = []byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

// Obscure uses rclone's standard AES-256-CTR secret obfuscation format.
func Obscure(plain string) (string, error) {
	block, err := aes.NewCipher(obscureKey)
	if err != nil {
		return "", err
	}
	raw := make([]byte, aes.BlockSize+len(plain))
	if _, err = rand.Read(raw[:aes.BlockSize]); err != nil {
		return "", err
	}
	cipher.NewCTR(block, raw[:aes.BlockSize]).XORKeyStream(raw[aes.BlockSize:], []byte(plain))
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// Reveal decodes a secret obscured with rclone's AES-256-CTR format.
func Reveal(obscured string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(obscured)
	if err != nil {
		return "", err
	}
	if len(raw) < aes.BlockSize {
		return "", errors.New("obscured secret is too short")
	}
	block, err := aes.NewCipher(obscureKey)
	if err != nil {
		return "", err
	}
	out := make([]byte, len(raw)-aes.BlockSize)
	cipher.NewCTR(block, raw[:aes.BlockSize]).XORKeyStream(out, raw[aes.BlockSize:])
	return string(out), nil
}

func NewManaged(opts Options) (*Target, error) {
	opts.Managed = true
	p := strings.Trim(opts.RemotePath, "/")
	switch opts.Provider {
	case "s3":
		if strings.TrimSpace(opts.Bucket) == "" {
			return nil, errors.New("s3 target requires bucket")
		}
		opts.Remote = "octo:" + opts.Bucket
		if p != "" {
			opts.Remote += "/" + p
		}
	case "webdav", "gdrive", "onedrive", "dropbox", "aliyundrive":
		opts.Remote = "octo:" + p
	default:
		return nil, fmt.Errorf("unsupported managed rclone provider %q", opts.Provider)
	}
	if opts.BackupDir != "" {
		backupPath := strings.Trim(opts.BackupDir, "/")
		if opts.Provider == "s3" {
			backupPath = strings.Trim(opts.Bucket+"/"+backupPath, "/")
		}
		opts.BackupDir = "octo:" + backupPath
	}
	if opts.Mode == "" {
		opts.Mode = "copy"
	}
	if err := Validate(opts.Mode, opts.Remote, opts.BackupDir, opts.ExtraFlags); err != nil {
		return nil, err
	}
	normalizedFlags, err := safeFlags(opts.ExtraFlags)
	if err != nil {
		return nil, err
	}
	opts.ExtraFlags = normalizedFlags
	if opts.Binary == "" {
		opts.Binary = "rclone"
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 15 * time.Minute
	}
	return &Target{opts: opts}, nil
}

func (t *Target) ID() string { return t.opts.ID }

func (t *Target) Sync(ctx context.Context, batch target.Batch) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, t.opts.Timeout)
	defer cancel()
	root := filepath.Join(batch.DataDir, "repos")
	git := gitcmd.New()
	paths := make(map[string]bool)
	var include []string
	count := 0
	for _, repo := range batch.Repositories {
		local := repo.LocalPath
		if !validPath(local) {
			return 0, errors.New("rclone received an invalid repository path")
		}
		if paths[local] {
			continue
		}
		if !realDirChain(root, local) || !git.Bare(ctx, filepath.Join(root, filepath.FromSlash(local))) {
			continue
		}
		paths[local] = true
		count++
		include = append(include, local)
		if validPath(repo.WikiPath) && realDirChain(root, repo.WikiPath) && git.Bare(ctx, filepath.Join(root, filepath.FromSlash(repo.WikiPath))) {
			include = append(include, repo.WikiPath)
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if t.opts.Mode == "sync" {
		if count == 0 || count < batch.LastSuccessCount-count {
			return 0, fmt.Errorf("rclone sync circuit breaker: %d valid local repositories, %d in the last successful backup", count, batch.LastSuccessCount)
		}
		for _, local := range batch.Archived {
			if !validPath(local) {
				return 0, errors.New("rclone received an invalid archived repository path")
			}
			// A live/unrouted repository can occupy a previously archived path.
			if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(local))); errors.Is(err, os.ErrNotExist) {
				include = append(include, local)
			}
		}
	}
	if count == 0 {
		return 0, nil
	}
	args := []string{t.opts.Mode}
	if t.opts.Managed {
		args = append(args, "--config="+os.DevNull)
	}
	if t.opts.Mode == "sync" {
		if !source.ValidSegment(batch.RunID) {
			return 0, errors.New("invalid rclone backup timestamp")
		}
		args = append(args, "--backup-dir", strings.TrimRight(t.opts.BackupDir, "/")+"/"+batch.RunID)
	}
	// A filter file passed through stdin keeps large repository inventories within OS argument limits.
	var filters strings.Builder
	for _, local := range include {
		fmt.Fprintf(&filters, "- /%s/lfs/logs\n- /%s/lfs/logs/**\n+ /%s/**\n", local, local, local)
	}
	// No paths outside this inventory are eligible for transfer or deletion.
	filters.WriteString("- /**\n")
	args = append(args, "--filter-from", "-")
	args = append(args, t.opts.ExtraFlags...)
	abs, err := filepath.Abs(root)
	if err != nil {
		return 0, errors.New("cannot resolve the rclone source directory")
	}
	args = append(args, "--", abs, t.opts.Remote)
	cmd := exec.CommandContext(ctx, t.opts.Binary, args...)
	cmd.Stdin = strings.NewReader(filters.String())
	cmd.Env = rcloneEnv()
	if t.opts.Managed {
		extraEnv, err := managedEnv(ctx, t.opts)
		if err != nil {
			return 0, err
		}
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return os.ErrProcessDone
	}
	cmd.WaitDelay = 2 * time.Second
	// Keep only a bounded stderr tail for a redacted user-facing failure summary.
	var stderr boundedBuffer
	stderr.limit = 4096
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			fallback := fmt.Sprintf("rclone %s failed (exit %d)", t.opts.Mode, exit.ExitCode())
			if summary := diagnosticSummary(stderr.Bytes(), t.opts); summary != "" {
				return 0, fmt.Errorf("%s: %s", fallback, summary)
			}
			return 0, errors.New(fallback)
		}
		return 0, errors.New("could not start rclone")
	}
	return count, nil
}

func rcloneEnv() []string {
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		// Preserve named backend configuration, but prevent environment overrides of transfer policy.
		if strings.HasPrefix(key, "RCLONE_") && (key != "RCLONE_CONFIG" && !strings.HasPrefix(key, "RCLONE_CONFIG_")) {
			continue
		}
		if strings.HasPrefix(key, "RCLONE_CONFIG_OCTO_") {
			continue
		}
		env = append(env, entry)
	}
	return env
}

func validPath(local string) bool {
	parts := strings.Split(local, "/")
	return len(parts) == 3 && source.ValidSegment(parts[0]) && source.ValidSegment(parts[1]) && source.ValidSegment(parts[2]) && strings.HasSuffix(parts[2], ".git")
}

func realDirChain(root, local string) bool {
	for _, part := range append([]string{""}, strings.Split(local, "/")...) {
		root = filepath.Join(root, part)
		if info, err := os.Lstat(root); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

func managedEnv(ctx context.Context, o Options) ([]string, error) {
	prefix := "RCLONE_CONFIG_OCTO_"
	types := map[string]string{"s3": "s3", "webdav": "webdav", "gdrive": "drive", "onedrive": "onedrive", "dropbox": "dropbox", "aliyundrive": "aliyundrive"}
	rcloneType, ok := types[o.Provider]
	if !ok {
		return nil, fmt.Errorf("unsupported managed rclone provider %q", o.Provider)
	}
	env := []string{prefix + "TYPE=" + rcloneType}
	add := func(k, v string) {
		if v != "" {
			env = append(env, prefix+k+"="+v)
		}
	}
	switch o.Provider {
	case "s3":
		add("ENV_AUTH", "false")
		add("ACCESS_KEY_ID", o.AccessKey)
		add("SECRET_ACCESS_KEY", o.Token)
		add("ENDPOINT", o.Endpoint)
		add("REGION", o.Region)
		provider := "Other"
		if o.Endpoint == "" {
			provider = "AWS"
		}
		if strings.Contains(strings.ToLower(o.Endpoint), ".r2.cloudflarestorage.com") {
			provider = "Cloudflare"
		}
		add("PROVIDER", provider)
	case "webdav":
		obscured, err := Obscure(o.Password)
		if err != nil {
			return nil, errors.New("could not obscure WebDAV credential")
		}
		add("URL", o.Endpoint)
		add("VENDOR", "other")
		add("USER", o.Username)
		add("PASS", obscured)
	default:
		token := o.Token
		var parsed map[string]any
		if json.Unmarshal([]byte(token), &parsed) == nil && parsed != nil {
			var driveID, driveType string
			if v, ok := parsed["_octo_drive_id"].(string); ok {
				driveID = strings.TrimSpace(v)
			} else if v, ok := parsed["drive_id"].(string); ok {
				driveID = strings.TrimSpace(v)
			}
			if v, ok := parsed["_octo_drive_type"].(string); ok {
				driveType = strings.TrimSpace(v)
			} else if v, ok := parsed["drive_type"].(string); ok {
				driveType = strings.TrimSpace(v)
			}
			delete(parsed, "_octo_drive_id")
			delete(parsed, "_octo_drive_type")
			if o.Provider == "onedrive" && driveID == "" {
				if accessTok, ok := parsed["access_token"].(string); ok && accessTok != "" {
					driveID, driveType = fetchOneDriveMeta(ctx, accessTok)
				}
			}
			if o.Provider == "onedrive" && driveID != "" {
				add("DRIVE_ID", driveID)
				if driveType == "" {
					driveType = "personal"
				}
				add("DRIVE_TYPE", driveType)
			}
			if cleanJSON, err := json.Marshal(parsed); err == nil {
				token = string(cleanJSON)
			}
		} else {
			var compact bytes.Buffer
			if json.Compact(&compact, []byte(token)) == nil {
				token = compact.String()
			}
		}
		add("TOKEN", token)
		add("CLIENT_ID", o.ClientID)
		add("CLIENT_SECRET", o.ClientSecret)
		if o.Provider == "aliyundrive" && !strings.HasPrefix(strings.TrimSpace(o.Token), "{") {
			add("REFRESH_TOKEN", o.Token)
		}
	}
	return env, nil
}

func fetchOneDriveMeta(ctx context.Context, accessToken string) (driveID, driveType string) {
	lCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(lCtx, http.MethodGet, "https://graph.microsoft.com/v1.0/me/drive?$select=id,driveType", nil)
	if err != nil {
		return "", ""
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", ""
	}
	var info struct {
		ID        string `json:"id"`
		DriveType string `json:"driveType"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&info) != nil {
		return "", ""
	}
	return strings.TrimSpace(info.ID), strings.TrimSpace(info.DriveType)
}

func (t *Target) Probe(ctx context.Context) (target.ProbeResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	remote := t.opts.Remote
	if t.opts.Managed {
		if t.opts.Provider == "s3" {
			remote = "octo:" + t.opts.Bucket
		} else {
			remote = "octo:"
		}
	}
	args := []string{"lsd", "--max-depth=1"}
	if t.opts.Managed {
		args = append(args, "--config="+os.DevNull)
	}
	args = append(args, "--", remote)
	cmd := exec.CommandContext(ctx, t.opts.Binary, args...)
	cmd.Env = rcloneEnv()
	if t.opts.Managed {
		extraEnv, err := managedEnv(ctx, t.opts)
		if err != nil {
			return target.ProbeResult{}, err
		}
		cmd.Env = append(cmd.Env, extraEnv...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); !errors.Is(err, syscall.ESRCH) {
			return err
		}
		return os.ErrProcessDone
	}
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return target.ProbeResult{}, ctx.Err()
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return target.ProbeResult{}, fmt.Errorf("rclone probe failed (exit %d)", exit.ExitCode())
		}
		return target.ProbeResult{}, errors.New("could not start rclone")
	}
	return target.ProbeResult{OK: true, Message: "rclone connection successful"}, nil
}
