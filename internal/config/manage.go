package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// ValidateStruct validates all configuration fields without loading environment tokens.
func ValidateStruct(cfg *Config) error {
	return cfg.validate()
}

// ValidateAndResolve validates cfg and resolves all required tokens from env, *_FILE, or managed secrets.
func ValidateAndResolve(cfg *Config) error {
	if err := cfg.validate(); err != nil {
		return err
	}
	return resolveAllTokens(cfg)
}

func resolveAllTokens(cfg *Config) error {
	accountByID := make(map[string]*Account, len(cfg.Accounts))
	for i := range cfg.Accounts {
		a := &cfg.Accounts[i]
		accountByID[a.ID] = a
		token, src, err := readManagedToken(cfg.Backup.DataDir, "account", a.ID)
		if err != nil {
			return err
		}
		if token == "" {
			token, src, err = readManagedToken(cfg.Backup.DataDir, "source", a.ID)
		}
		if token == "" {
			token, src, err = ReadTokenWithSource("", "account", "", a.TokenEnv)
		}
		if err != nil {
			return err
		}
		if token == "" {
			return fmt.Errorf("account %q requires %s, %s_FILE, or a saved WebUI token", a.ID, a.TokenEnv, a.TokenEnv)
		}
		a.Token, a.TokenSource = token, src
	}
	for i := range cfg.Sources {
		s := &cfg.Sources[i]
		if s.AccountID != "" {
			acct := accountByID[s.AccountID]
			s.Token, s.TokenSource = acct.Token, acct.TokenSource
			continue
		}
		token, src, err := ReadTokenWithSource(cfg.Backup.DataDir, "source", s.ID, s.TokenEnv)
		if err != nil {
			return err
		}
		if token == "" {
			return fmt.Errorf("source %q requires %s, %s_FILE, or a saved WebUI token", s.ID, s.TokenEnv, s.TokenEnv)
		}
		s.Token, s.TokenSource = token, src
	}
	for i := range cfg.Targets {
		t := &cfg.Targets[i]
		if t.Type == "rclone" {
			t.Token, t.TokenSource = "", "none"
			continue
		}
		token, src, err := ReadTargetSecret(cfg.Backup.DataDir, t)
		if err != nil {
			return err
		}
		if token == "" {
			return fmt.Errorf("target %q requires %s, %s_FILE, or a saved WebUI token", t.ID, t.TokenEnv, t.TokenEnv)
		}
		t.Token, t.TokenSource = token, src
		if t.OAuthClientID != "" {
			t.ClientSecret, t.ClientSecretSource, err = ReadClientSecret(cfg.Backup.DataDir, t.ID, t.Type, t.TokenEnv)
			if err != nil {
				return err
			}
		}
	}
	token, err := readToken("API_TOKEN")
	if err != nil {
		return err
	}
	cfg.HTTP.Token = token
	return nil
}

func readManagedToken(dataDir, kind, id string) (string, string, error) {
	if dataDir == "" || id == "" {
		return "", "none", nil
	}
	p, err := ManagedSecretPath(dataDir, kind, id)
	if err != nil {
		return "", "none", nil
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", "none", nil
	}
	if err != nil {
		return "", "", fmt.Errorf("cannot read managed secret for %s %q", kind, id)
	}
	value := strings.TrimSpace(string(raw))
	if value == "" {
		return "", "none", nil
	}
	if strings.ContainsFunc(value, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", "", fmt.Errorf("managed secret for %s %q contains invalid characters", kind, id)
	}
	return value, "managed", nil
}

func validateTargetSecret(provider, value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("secret must not be empty")
	}
	switch provider {
	case "gdrive", "onedrive", "dropbox", "aliyundrive":
		if !json.Valid([]byte(value)) {
			for _, r := range value {
				if r == 0 || r < 32 || r == 127 {
					return "", errors.New("secret contains invalid control characters")
				}
			}
			return value, nil
		}
		var compact bytes.Buffer
		if err := json.Compact(&compact, []byte(value)); err != nil {
			return "", errors.New("invalid OAuth token JSON")
		}
		return compact.String(), nil
	case "s3", "webdav":
		for _, r := range value {
			if r == 0 || r == '\r' || r == '\n' || r < 32 || r == 127 {
				return "", errors.New("secret contains invalid control characters")
			}
		}
		return value, nil
	default:
		for _, r := range value {
			if r <= ' ' || r > '~' {
				return "", errors.New("token contains invalid whitespace or control characters")
			}
		}
		return value, nil
	}
}

// WriteTargetSecret validates and stores a provider credential using target-specific formats.
func WriteTargetSecret(dataDir string, t Target, value string) error {
	clean, err := validateTargetSecret(t.Type, value)
	if err != nil {
		return err
	}
	return writeSecretPath(dataDir, "target", t.ID, "token", clean)
}

// ManagedClientSecretPath returns the path of an optional target OAuth client secret.
func ManagedClientSecretPath(dataDir, id string) (string, error) {
	if strings.TrimSpace(dataDir) == "" || !idPattern.MatchString(id) {
		return "", errors.New("invalid managed client secret identity")
	}
	return filepath.Join(dataDir, ".secrets", "target-"+id+".client_secret"), nil
}

func WriteManagedClientSecret(dataDir, id, value string) error {
	if strings.TrimSpace(value) == "" {
		return errors.New("client secret must not be empty")
	}
	for _, r := range value {
		if r == 0 || r < 32 || r == 127 {
			return errors.New("client secret contains invalid control characters")
		}
	}
	p, err := ManagedClientSecretPath(dataDir, id)
	if err != nil {
		return err
	}
	return atomicSecretWrite(p, value)
}

func writeSecretPath(dataDir, kind, id, suffix, value string) error {
	p, err := ManagedSecretPath(dataDir, kind, id)
	if err != nil {
		return err
	}
	if suffix != "token" {
		p = strings.TrimSuffix(p, ".token") + "." + suffix
	}
	return atomicSecretWrite(p, value)
}

func atomicSecretWrite(targetPath, value string) error {
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".secret-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(value + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), targetPath)
}

func ReadTargetSecret(dataDir string, t *Target) (string, string, error) {
	if dataDir != "" {
		p, err := ManagedSecretPath(dataDir, "target", t.ID)
		if err == nil {
			if raw, e := os.ReadFile(p); e == nil {
				value, e := validateTargetSecret(t.Type, string(raw))
				if e != nil {
					return "", "", fmt.Errorf("managed target secret for %q is invalid", t.ID)
				}
				return value, "managed", nil
			} else if !errors.Is(e, os.ErrNotExist) {
				return "", "", fmt.Errorf("cannot read managed target secret for %q", t.ID)
			}
		}
	}
	value, err := readTargetEnv(t.TokenEnv)
	if err != nil {
		return "", "", err
	}
	if value == "" {
		return "", "none", nil
	}
	value, err = validateTargetSecret(t.Type, value)
	if err != nil {
		return "", "", fmt.Errorf("target %q credential is invalid", t.ID)
	}
	return value, "env", nil
}

func readTargetEnv(name string) (string, error) {
	value := os.Getenv(name)
	file := os.Getenv(name + "_FILE")
	if value != "" && file != "" {
		return "", fmt.Errorf("set only one of %s and %s_FILE", name, name)
	}
	if file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("cannot read credential file specified by %s_FILE", name)
		}
		value = string(raw)
	}
	value = strings.TrimSpace(value)
	return value, nil
}

func ManagedSecretExists(dataDir, kind, id string) bool {
	p, e := ManagedSecretPath(dataDir, kind, id)
	if e != nil {
		return false
	}
	_, e = os.Stat(p)
	return e == nil
}
func ManagedClientSecretExists(dataDir, id string) bool {
	p, e := ManagedClientSecretPath(dataDir, id)
	if e != nil {
		return false
	}
	_, e = os.Stat(p)
	return e == nil
}

func ReadClientSecret(dataDir, id, provider, tokenEnv string) (string, string, error) {
	if dataDir != "" {
		if p, err := ManagedClientSecretPath(dataDir, id); err == nil {
			if raw, e := os.ReadFile(p); e == nil {
				return strings.TrimSpace(string(raw)), "managed", nil
			} else if !errors.Is(e, os.ErrNotExist) {
				return "", "", errors.New("cannot read managed OAuth client secret")
			}
		}
	}
	name := "OCTOBACKUP_OAUTH_" + strings.ToUpper(provider) + "_CLIENT_SECRET"
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v, "env", nil
	}
	if tokenEnv != "" {
		if v := strings.TrimSpace(os.Getenv(tokenEnv + "_CLIENT_SECRET")); v != "" {
			return v, "env", nil
		}
	}
	return "", "none", nil
}

// DeleteManagedSecret removes a managed source or target secret idempotently.
func DeleteManagedSecret(dataDir, kind, id string) error {
	p, err := ManagedSecretPath(dataDir, kind, id)
	if err != nil {
		return err
	}
	err = os.Remove(p)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	if err != nil {
		return err
	}
	if kind == "target" {
		if cp, e := ManagedClientSecretPath(dataDir, id); e == nil {
			if e = os.Remove(cp); e != nil && !errors.Is(e, os.ErrNotExist) {
				return e
			}
		}
	}
	return nil
}

// ManagedSecretPath returns the safe 0600 secret path under <dataDir>/.secrets/ (outside repos/).
func ManagedSecretPath(dataDir, kind, id string) (string, error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", errors.New("data_dir is required for managed secrets")
	}
	if kind != "source" && kind != "account" && kind != "target" {
		return "", errors.New("invalid secret kind")
	}
	if !idPattern.MatchString(id) {
		return "", errors.New("invalid secret identifier")
	}
	return filepath.Join(dataDir, ".secrets", kind+"-"+id+".token"), nil
}

// WriteManagedSecret atomically persists a WebUI-submitted token with 0600 permissions.
// Managed secrets live under <dataDir>/.secrets/ and are never written to config.yaml or synced by rclone.
func WriteManagedSecret(dataDir, kind, id, token string) error {
	value := strings.TrimSpace(token)
	if value == "" {
		return errors.New("token must not be empty")
	}
	if strings.ContainsFunc(value, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errors.New("token contains invalid whitespace or control characters")
	}
	targetPath, err := ManagedSecretPath(dataDir, kind, id)
	if err != nil {
		return err
	}
	dir := filepath.Dir(targetPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".secret-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(value + "\n"); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), targetPath); err != nil {
		return err
	}
	if parent, err := os.Open(dir); err == nil {
		_ = parent.Sync()
		_ = parent.Close()
	}
	return nil
}

// ReadTokenWithSource resolves a credential in order: managed WebUI secret -> env / *_FILE.
// A managed secret only exists when an administrator explicitly saves a token in the WebUI,
// allowing WebUI token updates to take effect immediately without restarting the process.
func ReadTokenWithSource(dataDir, kind, id, envName string) (string, string, error) {
	if dataDir != "" && id != "" {
		secretPath, err := ManagedSecretPath(dataDir, kind, id)
		if err == nil {
			raw, readErr := os.ReadFile(secretPath)
			if readErr == nil {
				val := strings.TrimSpace(string(raw))
				if val != "" {
					if strings.ContainsFunc(val, func(r rune) bool { return r <= ' ' || r > '~' }) {
						return "", "", fmt.Errorf("managed secret for %s %q contains invalid characters", kind, id)
					}
					return val, "managed", nil
				}
			} else if !errors.Is(readErr, os.ErrNotExist) {
				return "", "", fmt.Errorf("cannot read managed secret for %s %q", kind, id)
			}
		}
	}
	if strings.TrimSpace(envName) == "" {
		return "", "none", nil
	}
	envVal := strings.TrimSpace(os.Getenv(envName))
	fileEnv := os.Getenv(envName + "_FILE")
	if envVal != "" || fileEnv != "" {
		token, err := readToken(envName)
		if err != nil {
			return "", "", err
		}
		if fileEnv != "" {
			return token, "file", nil
		}
		return token, "env", nil
	}
	return "", "none", nil
}

// MarshalYAML encodes cfg into clean YAML (token fields have yaml:"-" and are never emitted).
func MarshalYAML(cfg Config) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// IsWritable checks whether configPath's directory allows atomic temp-file replacement.
func IsWritable(configPath string) bool {
	if strings.TrimSpace(configPath) == "" {
		return false
	}
	dir := filepath.Dir(configPath)
	tmp, err := os.CreateTemp(dir, ".octobackup-writecheck-*.tmp")
	if err != nil {
		return false
	}
	name := tmp.Name()
	_ = tmp.Close()
	_ = os.Remove(name)
	return true
}

// SaveAtomic writes cfg as YAML atomically to configPath.
func SaveAtomic(configPath string, cfg Config) error {
	raw, err := MarshalYAML(cfg)
	if err != nil {
		return err
	}
	dir := filepath.Dir(configPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	perm := os.FileMode(0600)
	if info, err := os.Stat(configPath); err == nil {
		perm = info.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(configPath)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), configPath); err != nil {
		return err
	}
	if parent, err := os.Open(dir); err == nil {
		_ = parent.Sync()
		_ = parent.Close()
	}
	return nil
}
