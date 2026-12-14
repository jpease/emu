// Package instance names the emu instance a process belongs to (EMU_INSTANCE, DECISIONS D-187). The default instance,
// with EMU_INSTANCE unset, keeps every name and label emu has always used. A named instance gets its own names for the
// objects that would otherwise collide on a Docker daemon (the proxy's containers, networks and volume, the compose
// project, the workspace volumes and the images emu builds) and labels everything it creates with NameLabel, so that
// each instance lists, counts and reaps only its own objects.
package instance

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Env selects the instance: empty for the default one.
const Env = "EMU_INSTANCE"

// NameLabel marks every container, network, volume and image a named instance creates with its name. The default
// instance's objects carry no such label.
const NameLabel = "emu.instance.name"

const maxNameLen = 20

var nameShape = regexp.MustCompile(`^[a-z0-9]+$`)

// Check accepts an instance name: empty (the default instance), or 1 to 20 lowercase letters and digits.
func Check(name string) error {
	if name == "" || len(name) <= maxNameLen && nameShape.MatchString(name) {
		return nil
	}
	return fmt.Errorf("%s=%q: an instance name is 1 to %d lowercase letters and digits", Env, name, maxNameLen)
}

// Name is this process's instance, from the environment; "" is the default instance. emu checks it when it loads its
// configuration.
func Name() string { return os.Getenv(Env) }

// holderMark starts the suffix HolderSuffix adds.
const holderMark = ", instance "

// HolderSuffix ends what this process writes into a lock shared by every instance on the host (a macOS VM slot, a
// machine cap slot): ", instance NAME" for a named instance, nothing for the default one. A refusal that lists the
// holders then names another instance's work as such.
func HolderSuffix() string {
	if name := Name(); name != "" {
		return holderMark + name
	}
	return ""
}

// OfHolder is the instance a holder text names (HolderSuffix): "" for the default instance.
func OfHolder(text string) string {
	if i := strings.LastIndex(text, holderMark); i >= 0 {
		return strings.TrimSpace(text[i+len(holderMark):])
	}
	return ""
}

// PrefixOf starts the name of every container, network and volume of instance name that another instance could also
// make: "emu-" for the default instance, "emu-NAME-" for a named one.
func PrefixOf(name string) string {
	if name == "" {
		return "emu-"
	}
	return "emu-" + name + "-"
}

// Object is this instance's name for an object whose default-instance name is "emu-" + base.
func Object(base string) string { return PrefixOf(Name()) + base }

// ImageOf is instance name's local image repository for repo, a default-instance repository: repo itself for the
// default instance, "emu-NAME." + repo for a named one. The dot keeps a named instance's images apart from every
// emu-<extension> repository (an extension name has no dot), and the repository stays one path component, which Docker
// Hub serves only from its curated library, never from a user's namespace.
func ImageOf(name, repo string) string {
	if name == "" {
		return repo
	}
	return "emu-" + name + "." + repo
}

// Image is ImageOf for this process's instance.
func Image(repo string) string { return ImageOf(Name(), repo) }

// Labels are the `--label` arguments that mark an object as this instance's: none for the default instance.
func Labels() []string {
	if n := Name(); n != "" {
		return []string{"--label", NameLabel + "=" + n}
	}
	return nil
}

// ListOf are the arguments that narrow a `docker ps`, `docker volume ls` or `docker network ls` to the objects of
// instance name, printing format for each. A named instance filters on its label. Docker cannot filter on a label's
// absence, so the default instance's format prints nothing, an empty line, for an object that carries one: callers
// skip empty lines.
func ListOf(name, format string) []string {
	if name != "" {
		return []string{"--filter", "label=" + NameLabel + "=" + name, "--format", format}
	}
	return []string{"--format", `{{if not (.Label "` + NameLabel + `")}}` + format + `{{end}}`}
}

// List is ListOf for this process's instance.
func List(format string) []string { return ListOf(Name(), format) }
