package keyproxy

import (
	"fmt"
	"slices"
	"strings"
)

// ProviderTool names a tool the provider runs on its own servers for the caller, which the forwarder refuses unless
// the host policy's provider_tools key re-allows it for the repo. Remote MCP servers and stored objects (files,
// stored responses, cached content, reusable containers) have no name here: they are never allowed.
type ProviderTool string

const (
	WebSearch     ProviderTool = "web_search"
	WebFetch      ProviderTool = "web_fetch"
	CodeExecution ProviderTool = "code_execution"
)

// ProviderTools is the fixed vocabulary of provider_tools and --provider-tools, in the order emu prints it.
var ProviderTools = []ProviderTool{WebSearch, WebFetch, CodeExecution}

// ParseProviderTool accepts one provider_tools value.
func ParseProviderTool(s string) (ProviderTool, error) {
	if t := ProviderTool(s); slices.Contains(ProviderTools, t) {
		return t, nil
	}
	return "", fmt.Errorf("unknown provider tool %q (want %s)", s, joinTools(ProviderTools, ", "))
}

// ParseProviderToolList parses the --provider-tools value: names separated by commas, "" for none. The result is in
// vocabulary order, each name once.
func ParseProviderToolList(s string) ([]ProviderTool, error) {
	var out []ProviderTool
	if s == "" {
		return nil, nil
	}
	for v := range strings.SplitSeq(s, ",") {
		t, err := ParseProviderTool(v)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return SortProviderTools(out), nil
}

// SortProviderTools is ts in vocabulary order without repeats.
func SortProviderTools(ts []ProviderTool) []ProviderTool {
	var out []ProviderTool
	for _, t := range ProviderTools {
		if slices.Contains(ts, t) {
			out = append(out, t)
		}
	}
	return out
}

// FormatProviderToolList is ts as --provider-tools takes it.
func FormatProviderToolList(ts []ProviderTool) string { return joinTools(ts, ",") }

// DescribeProviderTools says which provider-side tools a forwarder holding a key lets through, for a session banner.
func DescribeProviderTools(ts []ProviderTool) string {
	if len(ts) == 0 {
		return "provider-side tools refused"
	}
	return "provider-side tools allowed: " + joinTools(ts, ", ")
}

func joinTools(ts []ProviderTool, sep string) string {
	s := make([]string, len(ts))
	for i, t := range ts {
		s[i] = string(t)
	}
	return strings.Join(s, sep)
}

// toolSet is the provider tools one forwarder lets through.
type toolSet []ProviderTool

func (s toolSet) has(t ProviderTool) bool { return slices.Contains(s, t) }
