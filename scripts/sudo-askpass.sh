#!/bin/sh
#
# Asks for the Mac password in a window and prints it, for `sudo -A`.
#
# A cask that ships a .pkg (karabiner-elements, say) makes brew call sudo. Under
# Ansible there is no terminal for sudo to ask on, so it fails with "a terminal
# is required to read the password". Running `sudo -v` first doesn't help: brew
# clears sudo's cached credentials every time it starts.
#
# The roles point SUDO_ASKPASS here. sudo only runs it when it needs a password,
# so a run with no .pkg to install never shows the window. The password goes
# straight to sudo; nothing stores or logs it.

osascript 2>/dev/null <<'APPLESCRIPT' && exit 0
try
	tell me to activate
end try
set answer to display dialog "The nodramas install needs your Mac password to install an app." with title "nodramas" default answer "" with hidden answer buttons {"Cancel", "OK"} default button "OK" cancel button "Cancel" with icon caution
return text returned of answer
APPLESCRIPT

# Cancelled, or nobody is logged in to the desktop (over SSH) to show it to.
echo "nodramas: no password entered. Run 'brew install --cask <name>' in Terminal for the app that failed, then re-run." >&2
exit 1
