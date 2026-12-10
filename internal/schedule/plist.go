package schedule

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A schedule's LaunchAgent runs `emu schedule tick NAME` (tick.go): the schedule's stored record, not the plist, holds
// emu run's arguments, and emu starts them directly, so nothing the user typed is ever parsed by a shell.

// programArguments is the command line of the schedule's LaunchAgent.
func programArguments(name, emu string) []string {
	return []string{emu, "--no-input", "schedule", "tick", name}
}

// plist renders j as a launchd property list. Every string is XML-escaped, so an argument can hold any character
// xmlSafe accepts; the timer is StartInterval (seconds) or a daily StartCalendarInterval. The job does not run at
// load unless RunAtLoad is set, and runs as a Background process, so it yields to interactive work and other jobs on
// the machine, unless Interactive is set.
func (j Job) plist() string {
	var b strings.Builder
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\">\n<dict>\n")
	keyString(&b, "Label", j.Label)
	b.WriteString("\t<key>ProgramArguments</key>\n\t<array>\n")
	for _, a := range j.Argv {
		b.WriteString("\t\t<string>" + escape(a) + "</string>\n")
	}
	b.WriteString("\t</array>\n")
	b.WriteString("\t<key>EnvironmentVariables</key>\n\t<dict>\n")
	b.WriteString("\t\t<key>PATH</key>\n\t\t<string>" + escape(j.Path) + "</string>\n")
	for _, kv := range j.Env {
		k, v, _ := strings.Cut(kv, "=")
		b.WriteString("\t\t<key>" + escape(k) + "</key>\n\t\t<string>" + escape(v) + "</string>\n")
	}
	b.WriteString("\t</dict>\n")
	if j.When.Every > 0 {
		b.WriteString("\t<key>StartInterval</key>\n\t<integer>" + strconv.FormatInt(j.When.Every.Seconds(), 10) + "</integer>\n")
	} else {
		hour, minute := j.When.clock()
		b.WriteString("\t<key>StartCalendarInterval</key>\n\t<dict>\n")
		b.WriteString("\t\t<key>Hour</key>\n\t\t<integer>" + strconv.Itoa(hour) + "</integer>\n")
		b.WriteString("\t\t<key>Minute</key>\n\t\t<integer>" + strconv.Itoa(minute) + "</integer>\n")
		b.WriteString("\t</dict>\n")
	}
	if j.RunAtLoad {
		b.WriteString("\t<key>RunAtLoad</key>\n\t<true/>\n")
	} else {
		b.WriteString("\t<key>RunAtLoad</key>\n\t<false/>\n")
	}
	if !j.Interactive {
		keyString(&b, "ProcessType", "Background")
	}
	keyString(&b, "StandardOutPath", j.Log)
	keyString(&b, "StandardErrorPath", j.Log)
	b.WriteString("</dict>\n</plist>\n")
	return b.String()
}

func keyString(b *strings.Builder, key, value string) {
	b.WriteString("\t<key>" + key + "</key>\n\t<string>" + escape(value) + "</string>\n")
}

func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s)) // a strings.Builder never fails a write
	return b.String()
}

// xmlSafe reports whether s is valid UTF-8 made only of characters XML 1.0 can carry. xml.EscapeText would replace
// any other with U+FFFD, so a schedule would silently run something other than what was shown; it is refused instead.
func xmlSafe(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
		case r < 0x20, r >= 0xD800 && r <= 0xDFFF, r == 0xFFFE || r == 0xFFFF:
			return false
		}
	}
	return true
}

// envPairs picks from environ (KEY=VALUE, as os.Environ gives it) the variables a schedule's job and the reaper must
// share with the owner's shell: DOCKER_HOST and DOCKER_CONTEXT (which daemon) and EMU_* (which state and config). PATH
// is not among them; the job has its own. The result is sorted by name.
func envPairs(environ []string) []string {
	var r []string
	for _, kv := range environ {
		k, v, ok := strings.Cut(kv, "=")
		if ok && v != "" && (k == "DOCKER_HOST" || k == "DOCKER_CONTEXT" || strings.HasPrefix(k, "EMU_")) {
			r = append(r, kv)
		}
	}
	slices.Sort(r)
	return r
}

// plistEnv reads the EnvironmentVariables dictionary of a property list in XML form (what Job.plist writes and
// `plutil -convert xml1` leaves), by name; PATH, which a job sets itself, is left out. No dictionary is an empty map.
func plistEnv(data []byte) (map[string]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	env := map[string]string{}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return env, nil
		}
		if err != nil {
			return nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "key" {
			continue
		}
		var k string
		if err := dec.DecodeElement(&k, &start); err != nil {
			return nil, err
		}
		if k != "EnvironmentVariables" {
			continue
		}
		return envDict(dec, env)
	}
}

// envDict reads the <dict> that follows an EnvironmentVariables key: key, string pairs up to its end.
func envDict(dec *xml.Decoder, env map[string]string) (map[string]string, error) {
	opened, name := false, ""
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch {
			case !opened && t.Name.Local == "dict":
				opened = true
			case opened && t.Name.Local == "key":
				if err := dec.DecodeElement(&name, &t); err != nil {
					return nil, err
				}
			case opened:
				var v string
				if err := dec.DecodeElement(&v, &t); err != nil {
					return nil, err
				}
				if name != "PATH" {
					env[name] = v
				}
			}
		case xml.EndElement:
			if opened && t.Name.Local == "dict" {
				return env, nil
			}
		}
	}
}

// PlistProgram reads the program of a property list in XML form: the first string of its ProgramArguments array, the
// binary launchd runs. It fails when there is none.
func PlistProgram(data []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	inKey := false
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return "", errors.New("no ProgramArguments")
		}
		if err != nil {
			return "", err
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch {
		case start.Name.Local == "key":
			var k string
			if err := dec.DecodeElement(&k, &start); err != nil {
				return "", err
			}
			inKey = k == "ProgramArguments"
		case inKey && start.Name.Local == "string":
			var s string
			if err := dec.DecodeElement(&s, &start); err != nil {
				return "", err
			}
			return s, nil
		}
	}
}
