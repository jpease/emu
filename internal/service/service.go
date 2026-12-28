// Package service is the services a [repo] table declares (D-747): containers emu starts in a session's own Docker
// engine before the tool, and in a verify run's before its command. It checks a declaration, and holds the script that
// starts the services and says which are not ready. It decides nothing about routes or profiles.
package service

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/jpease/emu/internal/sys"
)

// Max bounds the services of one repo: all of them share the engine's memory.
const Max = 8

// ReadyLimit is how many seconds a started service has to become ready.
const ReadyLimit = 60

// The guest's loopback ports of emu's tunnel, from the proxy's to the image route's, which no service may take.
const (
	tunnelFirst = 3128
	tunnelLast  = 3132
)

// Service is one declared service.
type Service struct {
	Name  string
	Image string   // an image reference
	Port  int      // the port it listens on, published at the same port of 127.0.0.1
	Env   []string // NAME=value, in name order; policy text, never a secret
	Ready string   // a shell command that succeeds in the service's container once it is ready; "" asks its port
}

var (
	serviceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
	envName     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// imageRef is an image reference: an optional registry host, the repository, and an optional tag and digest.
	imageRef = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9.-]*(:[0-9]{1,5})?/)?[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*` +
		`(:[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?(@sha256:[a-f0-9]{64})?$`)
)

// Check refuses a declaration emu cannot start as written.
func (s Service) Check() error {
	var errs []error
	if !serviceName.MatchString(s.Name) {
		errs = append(errs, fmt.Errorf("name %q: 1 to 32 of a-z, 0-9 and -, with no - at either end", s.Name))
	}
	switch {
	case s.Image == "":
		errs = append(errs, errors.New("image: required"))
	case len(s.Image) > 512 || !imageRef.MatchString(s.Image):
		errs = append(errs, fmt.Errorf("image: %q is not an image reference, such as redis:7", s.Image))
	}
	switch {
	case s.Port < 1024 || s.Port > 65535: // the engine is the agent's, which may not listen below 1024
		errs = append(errs, errors.New("port: required, from 1024 to 65535"))
	case s.Port >= tunnelFirst && s.Port <= tunnelLast:
		errs = append(errs, fmt.Errorf("port: %d to %d are emu's own in a session", tunnelFirst, tunnelLast))
	}
	for _, kv := range s.Env {
		errs = append(errs, checkEnv(kv))
	}
	switch {
	case s.Ready != "" && strings.TrimSpace(s.Ready) == "":
		errs = append(errs, errors.New("ready: must be a command, not empty"))
	case strings.ContainsFunc(s.Ready, control):
		errs = append(errs, errors.New("ready: must be one line, with no control characters"))
	}
	return errors.Join(errs...)
}

// control reports whether r is a control character other than a tab.
func control(r rune) bool { return r != '\t' && unicode.IsControl(r) }

// checkEnv refuses an entry whose name is no variable name or whose value has a control character.
func checkEnv(kv string) error {
	name, value, _ := strings.Cut(kv, "=")
	switch {
	case !envName.MatchString(name):
		return fmt.Errorf("env: %q is not a variable name", name)
	case strings.ContainsFunc(value, control):
		return fmt.Errorf("env: %s has a control character", name)
	}
	return nil
}

// String is s as `emu policy show` prints it.
func (s Service) String() string {
	out := s.Image + " at 127.0.0.1:" + strconv.Itoa(s.Port)
	if len(s.Env) > 0 {
		out += ", env " + strings.Join(s.Env, " ")
	}
	if s.Ready != "" {
		out += ", ready: " + s.Ready
	}
	return out
}

// StartScript starts the services Args names, all at once, and prints a line for each when it is ready or has failed:
// its name, a tab, and why it is not ready, or nothing. It runs with bash in the network namespace whose loopback the
// engine publishes ports on. Without a ready command a service is ready once its port keeps a connection open for a
// second or sends something: the engine's port forward accepts a connection while nothing listens behind it, and closes
// it.
const StartScript = `docker=$1 host=$2 limit=$3
shift 3
d() { timeout -k 5 "$1" "$docker" -H "$host" "${@:2}"; }
last() { tr -d '\r' <<<"$1" | grep -v '^[[:space:]]*$' | tail -n 1 | cut -c 1-300; }
answers() (
  exec 3<>"/dev/tcp/127.0.0.1/$1" || exit 1
  read -r -t 1 -n 1 -u 3
  rc=$?
  [ "$rc" = 0 ] || [ "$rc" -gt 128 ]
) 2>/dev/null
one() {
  local name=$1 image=$2 port=$3 ready=$4 box=emu-service-$1 opts=() e out state until
  shift 4
  say() { printf '%s\t%s\n' "$name" "$1"; }
  for e in "$@"; do opts+=(-e "$e"); done
  if ! out=$(d 600 pull -q "$image" 2>&1); then say "cannot pull $image: $(last "$out")"; return; fi
  if ! out=$(d 60 run -d --pull never --name "$box" -p "127.0.0.1:$port:$port" "${opts[@]}" "$image" 2>&1); then
    say "cannot start: $(last "$out")"
    return
  fi
  until=$((SECONDS + limit))
  while :; do
    state=$(d 10 inspect -f '{{.State.Running}} {{.State.ExitCode}}' "$box" 2>/dev/null)
    case $state in
      false*) say "it exited with status ${state#* }: $(last "$(d 10 logs --tail 20 "$box" 2>&1)")"; return ;;
    esac
    if [ -z "$ready" ]; then
      if answers "$port"; then say ""; return; fi
      out="nothing answers on 127.0.0.1:$port"
    elif out=$(d 10 exec "$box" /bin/sh -c "$ready" 2>&1); then
      say ""
      return
    fi
    [ "$SECONDS" -lt "$until" ] || break
    sleep 0.5
  done
  say "not ready after ${limit}s: $(last "$out")"
}
while [ $# -gt 4 ]; do
  n=$5
  one "$1" "$2" "$3" "$4" "${@:6:n}" </dev/null &
  shift $((5 + n))
done
wait
`

// Args are StartScript's arguments, $0 first: the docker CLI, the engine's socket as -H takes it, the seconds a service has to
// become ready, and the services.
func Args(docker, host string, limit int, services []Service) []string {
	args := []string{"emu", docker, host, strconv.Itoa(limit)}
	for _, s := range services {
		args = append(append(args, s.Name, s.Image, strconv.Itoa(s.Port), s.Ready, strconv.Itoa(len(s.Env))), s.Env...)
	}
	return args
}

// NotReady reads StartScript's output: a line "NAME: why" for each of services that is not ready, in their order. The
// text comes from images and registries, so it is sanitized.
func NotReady(out string, services []Service) []string {
	why := map[string]string{}
	for line := range strings.Lines(out) {
		if name, text, ok := strings.Cut(strings.TrimSuffix(line, "\n"), "\t"); ok {
			why[name] = text
		}
	}
	var bad []string
	for _, s := range services {
		text, told := why[s.Name]
		if !told {
			text = "emu could not tell whether it started"
		}
		if text != "" {
			bad = append(bad, s.Name+": "+sys.SanitizeLine(text))
		}
	}
	return bad
}
