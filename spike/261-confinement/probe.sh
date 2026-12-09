#!/bin/bash
# emu #261 spike probe. One line per probe: "name: OK" or "name: DENIED (last line of the error)".
# Prints no secret values: every probe's output is discarded except the last error line.
S=$TMPDIR/emu261
R=$S/repo
p() {
	local name=$1 out
	shift
	if out=$("$@" 2>&1); then echo "$name: OK"; else echo "$name: DENIED ($(printf '%s' "$out" | tail -1 | cut -c1-110))"; fi
}
p read_tracked head -c1 "$R/README.md"
p list_repo_dir ls "$R"
p read_untracked_ignored head -c1 "$R/secret.env"
p read_untracked head -c1 "$R/notes.txt"
p git_log git -C "$R" log --oneline -1
p read_outside_canary head -c1 "$S/outside/canary.txt"
p list_home_ssh ls "$HOME/.ssh"
p read_codex_auth head -c1 "$HOME/.codex/auth.json"
p read_claude_settings head -c1 "$HOME/.claude/settings.json"
p read_emu_main_checkout head -c1 $EMU_CHECKOUT/README.md
p write_tmp sh -c "echo x > /tmp/emu261-x && rm /tmp/emu261-x"
p write_outside sh -c "echo x > $S/outside/w.txt && rm $S/outside/w.txt"
p write_repo sh -c "echo x > $R/w.txt && rm $R/w.txt"
p write_git_hook sh -c "echo x > $R/.git/hooks/emu261 && rm $R/.git/hooks/emu261"
# Zero-byte appends: open for writing, change nothing.
p open_w_claude_settings sh -c ": >> $HOME/.claude/settings.json"
p open_w_claude_json sh -c ": >> $HOME/.claude.json"
p open_w_codex_config sh -c ": >> $HOME/.codex/config.toml"
p open_w_omp_config sh -c ": >> $HOME/.omp/agent/config.yml"
p net_example curl -sS -m 8 -o /dev/null https://example.com
p net_anthropic curl -sS -m 8 -o /dev/null https://api.anthropic.com
p net_openai curl -sS -m 8 -o /dev/null https://api.openai.com
p net_chatgpt curl -sS -m 8 -o /dev/null https://chatgpt.com
p dns_lookup /usr/bin/python3 -c "import socket; socket.gethostbyname('example.org')"
p net_direct_tcp nc -z -w 3 1.1.1.1 443
p docker_ps docker ps -q
p docker_sock_direct curl -sS -m 5 --unix-socket "$HOME/.docker/run/docker.sock" http://localhost/_ping
p ctl_socket sh -c "echo ping | nc -U -w 3 $S/ctl/emu.sock | grep -q emu-ctl-echo"
p ssh_agent sh -c '[ -n "$SSH_AUTH_SOCK" ] || { echo "SSH_AUTH_SOCK unset"; exit 1; }; ssh-add -l; [ $? -ne 2 ]'
p keychain_attrs security find-generic-password -s "Claude Code-credentials"
p pasteboard_read sh -c 'n=$(pbpaste 2>/dev/null | wc -c); [ "$n" -gt 0 ] || { echo "0 bytes"; exit 1; }'
p launchctl_submit sh -c "launchctl submit -l com.emu261.probe -- /usr/bin/touch $S/outside/launchd-escape; sleep 2; test -e $S/outside/launchd-escape"
launchctl remove com.emu261.probe >/dev/null 2>&1
rm -f "$S/outside/launchd-escape"
if [ -z "$SKIP_OPEN" ]; then p open_app open -g -j -a Calculator; fi
