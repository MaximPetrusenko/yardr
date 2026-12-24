package agents

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// The fetches yardr is built with, by the systems each kind has a file for,
// and no other: a kind that is not here has no fetch, because its maker's way
// was not verified, which is what says it is installed by hand.
func TestFetchOfHarnessFiles(t *testing.T) {
	macAndLinux := []string{"darwin/amd64", "darwin/arm64", "linux/amd64", "linux/arm64"}
	systems := map[string][]string{
		"claude":  macAndLinux,
		"codex":   macAndLinux,
		"agy":     macAndLinux,
		"copilot": macAndLinux,
	}
	for _, h := range Harnesses {
		want := systems[h.Kind]
		if h.Fetch == nil {
			if want != nil {
				t.Errorf("%s: no fetch, want one for %v", h.Kind, want)
			}
			if h.Fetch.For("darwin", "arm64", "/Users/x") != nil {
				t.Errorf("%s: a download of no fetch", h.Kind)
			}
			continue
		}
		if got := slices.Sorted(maps.Keys(h.Fetch.Targets)); !slices.Equal(got, want) {
			t.Errorf("%s has a file for %v, want %v", h.Kind, got, want)
		}
		for _, system := range want {
			goos, arch, _ := strings.Cut(system, "/")
			d := h.Fetch.For(goos, arch, "/home/x")
			if d == nil || d.Path != "/home/x/.local/bin/"+h.Kind || d.Version != h.Fetch.Version || d.Verified != h.Fetch.Verified ||
				d.URL == "" || len(d.SHA256) != 64 || d.Size == 0 {
				t.Errorf("%s on %s: %+v", h.Kind, system, d)
			}
		}
		if d := h.Fetch.For("windows", "amd64", "/home/x"); d != nil {
			t.Errorf("%s is fetched on windows/amd64: %+v", h.Kind, d)
		}
	}
	// Claude Code is put in place by its own install command, of the very
	// version that was fetched; codex, agy and copilot are each the one member
	// of their archive.
	claude, codex, agy, copilot := byName["claude"].Fetch, byName["codex"].Fetch, byName["agy"].Fetch, byName["copilot"].Fetch
	if got := strings.Join(claude.Run, " "); got != "install "+claude.Version {
		t.Errorf("claude is run with %q", got)
	}
	if codex.Run != nil || agy.Run != nil {
		t.Errorf("codex is run with %q, agy with %q", codex.Run, agy.Run)
	}
	if copilot.Run != nil {
		t.Errorf("copilot is run with %q", copilot.Run)
	}
	// Each system has its own file, by the names the makers give the systems.
	for system, name := range map[string]struct{ claude, codex, agy, copilot string }{
		"darwin/arm64": {"darwin-arm64", "codex-aarch64-apple-darwin", "darwin-arm/cli_mac_arm64", "copilot-darwin-arm64"},
		"darwin/amd64": {"darwin-x64", "codex-x86_64-apple-darwin", "darwin-x64/cli_mac_x64", "copilot-darwin-x64"},
		"linux/arm64":  {"linux-arm64", "codex-aarch64-unknown-linux-musl", "linux-arm/cli_linux_arm64", "copilot-linux-arm64"},
		"linux/amd64":  {"linux-x64", "codex-x86_64-unknown-linux-musl", "linux-x64/cli_linux_x64", "copilot-linux-x64"},
	} {
		if f := claude.Targets[system]; !strings.HasSuffix(f.URL, "/"+name.claude+"/claude") || f.Member != "" {
			t.Errorf("claude on %s: %+v", system, f)
		}
		if f := codex.Targets[system]; f.Member != name.codex || !strings.HasSuffix(f.URL, "/"+name.codex+".tar.gz") {
			t.Errorf("codex on %s: %+v", system, f)
		}
		if f := agy.Targets[system]; f.Member != "antigravity" || !strings.HasSuffix(f.URL, "/"+name.agy+".tar.gz") {
			t.Errorf("agy on %s: %+v", system, f)
		}
		if f := copilot.Targets[system]; f.Member != "copilot" || !strings.HasSuffix(f.URL, "/v"+copilot.Version+"/"+name.copilot+".tar.gz") {
			t.Errorf("copilot on %s: %+v", system, f)
		}
	}
}

// A fetch that a program could not go by, or that would fetch what was not
// verified, is refused when the file is read.
func TestFetchCheck(t *testing.T) {
	good := func() *store.Fetch {
		return &store.Fetch{
			Verified: store.Verified{From: "https://tool.example/install", On: "2026-10-13"},
			Version:  "1.2.3", Path: "~/.local/bin/tool",
			Targets: map[string]store.FetchFile{
				"darwin/arm64": {
					URL: "https://tool.example/1.2.3/tool.tar.gz", SHA256: strings.Repeat("a1", 32), Size: 10, Member: "tool-arm64"},
				// A Linux box is a system a fetch may name (herdr's).
				"linux/amd64": {URL: "https://tool.example/1.2.3/tool-linux", SHA256: strings.Repeat("b2", 32), Size: 10},
			},
		}
	}
	if err := good().Check("tool"); err != nil {
		t.Fatalf("a good fetch: %v", err)
	}
	for want, spoil := range map[string]func(f *store.Fetch){
		"verified.from":                     func(f *store.Fetch) { f.Verified.From = "http://tool.example/install" },
		"verified.on":                       func(f *store.Fetch) { f.Verified.On = "13 Oct 2026" },
		"no version":                        func(f *store.Fetch) { f.Version = "" },
		"under the home":                    func(f *store.Fetch) { f.Path = "/usr/local/bin/tool" },
		"is not a clean":                    func(f *store.Fetch) { f.Path = "~/../other/tool" },
		"does not end in":                   func(f *store.Fetch) { f.Path = "~/.local/bin/other" },
		"no targets":                        func(f *store.Fetch) { f.Targets = nil },
		"an empty argument":                 func(f *store.Fetch) { f.Run = []string{"install", ""} },
		"only a Mac or a Linux box fetches": func(f *store.Fetch) { f.Targets["windows/amd64"] = f.Targets["darwin/arm64"] },
		"no https address": func(f *store.Fetch) {
			f.Targets["darwin/arm64"] = store.FetchFile{URL: "http://tool.example/1.2.3/tool", SHA256: strings.Repeat("a1", 32), Size: 10}
		},
		"does not name version": func(f *store.Fetch) {
			f.Targets["darwin/arm64"] = store.FetchFile{URL: "https://tool.example/latest/tool", SHA256: strings.Repeat("a1", 32), Size: 10}
		},
		"64 lower-case hex": func(f *store.Fetch) {
			f.Targets["darwin/arm64"] = store.FetchFile{URL: "https://tool.example/1.2.3/tool", SHA256: strings.Repeat("A1", 32), Size: 10}
		},
		"no size": func(f *store.Fetch) {
			f.Targets["darwin/arm64"] = store.FetchFile{URL: "https://tool.example/1.2.3/tool", SHA256: strings.Repeat("a1", 32)}
		},
		"plain file name": func(f *store.Fetch) {
			f.Targets["darwin/arm64"] = store.FetchFile{URL: "https://tool.example/1.2.3/tool", SHA256: strings.Repeat("a1", 32), Size: 10, Member: "../tool"}
		},
	} {
		f := good()
		spoil(f)
		if err := f.Check("tool"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want an error with %q, got %v", want, err)
		}
	}
}
