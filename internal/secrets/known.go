package secrets

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
)

// known is a place where tools keep keys and tokens. They are only suggested.
type known struct {
	path string
	what string
	// signIn marks a session that signing in again replaces. Offered, never ticked:
	// it changes all the time, so a backup of it is out of date within days.
	signIn bool
	// only is what has to be in a file that usually holds plain settings, or on a
	// Mac usually leaves its token in the Keychain.
	only string
}

var usual = []known{
	{path: ".ssh", what: "SSH keys"},
	{path: ".gnupg", what: "GPG keys"},
	{path: ".zsh_keys", what: "tokens for your shell"},
	{path: ".zshrc.local", what: "this machine's shell settings"},
	{path: ".bashrc.local", what: "this machine's shell settings"},
	{path: ".secrets", what: "tokens"},
	{path: ".env", what: "tokens"},
	{path: ".netrc", what: "passwords for servers"},
	{path: ".git-credentials", what: "git passwords"},
	{path: ".config/git/credentials", what: "git passwords"},
	{path: ".pgpass", what: "Postgres passwords"},
	{path: ".my.cnf", what: "MySQL password", only: `(?i)password`},
	{path: ".password-store", what: "pass"},

	{path: ".config/op", what: "1Password command line"},
	{path: ".config/sops", what: "sops keys"},
	{path: "Library/Application Support/sops", what: "sops keys"},
	{path: ".config/age", what: "age keys"},

	// Apple lets each of these be downloaded once.
	{path: ".appstoreconnect", what: "App Store Connect keys"},
	{path: ".private_keys", what: "App Store Connect keys"},

	{path: ".aws/credentials", what: "AWS keys"},
	{path: ".aws/config", what: "AWS profiles"},
	{path: ".kube/config", what: "Kubernetes clusters"},
	{path: ".terraform.d/credentials.tfrc.json", what: "Terraform and OpenTofu tokens"},
	{path: ".terraformrc", what: "Terraform tokens", only: `(?i)token`},
	{path: ".tofurc", what: "OpenTofu tokens", only: `(?i)token`},
	{path: ".docker/config.json", what: "Docker registry passwords", only: `"auth"\s*:\s*"[^"]`},
	{path: ".config/rclone/rclone.conf", what: "rclone storage keys"},
	{path: ".s3cfg", what: "S3 keys"},
	{path: ".config/ngrok/ngrok.yml", what: "ngrok token", only: `(?i)authtoken`},
	{path: "Library/Application Support/ngrok/ngrok.yml", what: "ngrok token", only: `(?i)authtoken`},

	{path: ".npmrc", what: "npm token", only: `(?i)_auth|_password`},
	{path: ".yarnrc.yml", what: "yarn token", only: `(?i)npmAuth`},
	{path: ".pypirc", what: "PyPI token"},
	{path: ".cargo/credentials.toml", what: "crates.io token"},
	{path: ".gem/credentials", what: "RubyGems key"},
	{path: ".composer/auth.json", what: "Composer tokens"},
	{path: ".m2/settings.xml", what: "Maven passwords", only: `(?i)<password>`},
	{path: ".gradle/gradle.properties", what: "Gradle passwords", only: `(?i)password|token|secret`},

	{path: ".config/gh/hosts.yml", what: "GitHub", signIn: true, only: `oauth_token`},
	{path: ".config/glab-cli/config.yml", what: "GitLab", signIn: true, only: `token:[ \t]*[^\s#]`},
	{path: ".fly/config.yml", what: "Fly", signIn: true, only: `access_token`},
	{path: ".expo/state.json", what: "Expo", signIn: true, only: `sessionSecret`},
	{path: ".doppler/.doppler.yaml", what: "Doppler", signIn: true, only: `\bdp\.\w+\.`},
	{path: ".sentryclirc", what: "Sentry", signIn: true, only: `(?i)token`},
	{path: ".config/stripe/config.toml", what: "Stripe", signIn: true},
	{path: ".config/gcloud/application_default_credentials.json", what: "Google Cloud", signIn: true},
	{path: ".claude/.credentials.json", what: "Claude Code", signIn: true},
	{path: ".codex/auth.json", what: "Codex", signIn: true},
}

// here says whether there is something worth offering. What it reads goes nowhere.
func (k known) here(home string) bool {
	full := filepath.Join(home, k.path)
	if k.only == "" {
		_, err := os.Lstat(full)
		return err == nil
	}
	// Stat first: opening a pipe would wait for ever.
	if st, err := os.Stat(full); err != nil || !st.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(full)
	if err != nil {
		return false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1<<20))
	return err == nil && regexp.MustCompile(k.only).Match(b)
}
