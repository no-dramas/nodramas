package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/no-dramas/nodramas/internal/steps"
	"github.com/no-dramas/nodramas/internal/term"
)

// demo is the installer with nothing behind it, to see the screens without a new
// Mac to spare.
func demo(sh *term.Shell) []steps.Step {
	begin := time.Now()
	after := func(d time.Duration) func(context.Context) bool {
		return func(context.Context) bool { return time.Since(begin) > d }
	}
	sleep := func(d string) func(context.Context, func(steps.Progress)) error {
		return func(ctx context.Context, _ func(steps.Progress)) error {
			return sh.Run(ctx, term.Script("sleep "+d+" && echo done"))
		}
	}
	apps := []string{"starship", "neovim", "ripgrep", "terragrunt", "cocoapods", "ghostty", "zed", "docker-desktop"}
	tries := 0
	return []steps.Step{
		{ID: "homebrew", Title: "Homebrew", Run: sleep("2")},
		{ID: "ansible", Title: "Ansible", Needs: []string{"homebrew"}, Run: sleep("1")},
		{ID: "github", Title: "GitHub sign-in", Kind: steps.Terminal, Needs: []string{"ansible"},
			Text:    "Your settings are on GitHub, so this Mac needs to sign in.\n\nPress return, answer the questions, and finish in the browser window that opens.",
			Command: "echo 'gh would ask you to sign in here.'; read -r -p 'Press return: '"},
		{ID: "settings", Title: "Your settings", Needs: []string{"github"}, Run: sleep("1")},
		{ID: "apps", Title: "Apps and tools", Needs: []string{"settings"},
			Run: func(ctx context.Context, p func(steps.Progress)) error {
				tries++
				for i, a := range apps {
					p(steps.Progress{Now: "Installing " + a, Done: i, Total: len(apps)})
					line := fmt.Sprintf(`for i in 10 40 70 100; do printf '\r\033[34m==>\033[0m Downloading %s %%3d%%%%' $i; sleep .4; done; echo; echo '🍺  %s installed'`, a, a)
					if err := sh.Run(ctx, term.Script(line)); err != nil {
						return err
					}
				}
				if tries <= steps.Tries {
					return errors.New("terragrunt didn't install. Everything else did. The download timed out.")
				}
				return nil
			}},
		{ID: "dotfiles", Title: "Dotfiles and agents", Needs: []string{"settings"}, After: []string{"apps"}, Run: sleep("2")},
		{ID: "xcode", Title: "Install Xcode", Kind: steps.Manual, Needs: []string{"settings"}, Open: "https://developer.apple.com/xcode/",
			Text:  "1. Press o to open Xcode in the App Store\n2. Sign in, then press Get and Install\n3. Come back here and press return\n\nIt's a big download. I'll watch for it and carry on with everything else.",
			Check: after(90 * time.Second)},
		{ID: "xcode-finish", Title: "Finish Xcode", Needs: []string{"xcode"}, After: []string{"dotfiles"}, Run: sleep("3")},
		{ID: "karabiner", Title: "Allow Karabiner", Kind: steps.Manual, After: []string{"xcode-finish"},
			Text: "Open Karabiner and allow it in System Settings."},
	}
}
