package hooks

import (
	"fmt"
	"slices"
	"strings"

	"yardr.dev/yardr/internal/source"
)

// LinkSources lists the sources among decls a bead's link can name an issue
// of (yardr link), sorted.
func LinkSources(decls ...*source.Declaration) []string {
	return capableOf(decls, Declared.linked)
}

// NamesOrNone joins names as an error names what the yard's sources can
// do, with sep between them: "none of the yard's sources" when nothing
// can.
func NamesOrNone(names []string, sep string) string {
	if len(names) == 0 {
		return "none of the yard's sources"
	}
	return strings.Join(names, sep)
}

// PullerFor is the declared source d of that name, if it has pull requests
// (capable): a bead can track one (dispatch.Job.Pull), and a delivery of a CI
// run names its pull request by repository and number alone.
func PullerFor(source string, d *source.Declaration) (Declared, bool) {
	return capable(source, d, "", "", Declared.pulls)
}

// ThreadAlias is the other URL the source uses for the same numbered
// thread: an issue and its pull request share their groups, and a bead
// may have been linked with either form. "" when raw names no thread of
// the source's, or the source has one shape alone, or its shapes number
// apart (link.pull.apart): an issue and a pull request of one number are
// then two threads, and a caller looks no further than the URL it has.
func ThreadAlias(name string, d *source.Declaration, raw string) string {
	if _, ok := PullerFor(name, d); !ok {
		return ""
	}
	host, path, ok := d.LinkPath(raw)
	if !ok {
		return ""
	}
	alias, ok := d.Link.AliasOf(path)
	if !ok {
		return ""
	}
	return source.OnHost(alias, host)
}

// PullParts reads the repository and the number from a pull request URL
// of the source's: "" when raw is no pull request URL of a source with
// pull requests.
func PullParts(source string, d *source.Declaration, raw string) (repo, number string) {
	if _, ok := PullerFor(source, d); !ok {
		return "", ""
	}
	if _, path, ok := d.LinkPath(raw); ok {
		repo, number, _ = d.Link.PullParts(path)
	}
	return repo, number
}

// NamesIssue reports whether raw, the URL of a delivery's thread, is an issue
// or pull request of the source's: one its link shape reads. A thread with no
// URL, and a source that declares no link shape, are taken to be: nothing
// says they are not. A thread that is not has no comments to answer in and no
// status to set; the branch a CI run on no pull request belongs to is one.
func NamesIssue(source string, d *source.Declaration, raw string) bool {
	dec, ok := capable(source, d, "", "", Declared.linked)
	return !ok || dec.namesIssue(raw)
}

// namesIssue is NamesIssue for the declared source d.
func (d Declared) namesIssue(raw string) bool {
	if raw == "" || d.D.Link == nil {
		return true
	}
	_, err := d.IssueThread(raw)
	return err == nil
}

// IssueWithHooks is the source and the fixed form of the issue raw names: the
// source, one of decls, the yard's declared sources, is told by the URL's
// host. Two URLs are of the same issue exactly when their fixed forms are
// equal. Where several sources share the host, those the yard has a hook of
// are tried first (hooked, by name; nil for none), then the others, each in
// the order given, and the first that reads the URL as an issue wins. A URL
// none reads gets the error of the first on its host, and one on no known
// host the list of hosts.
func IssueWithHooks(raw string, decls []*source.Declaration, hooked map[string]bool) (name, fixed string, err error) {
	u, err := source.IssueURL(raw)
	if err != nil {
		return "", "", err
	}
	var firstErr error
	for _, hook := range []bool{true, false} {
		for _, d := range decls {
			if d == nil || hooked[d.Name] != hook {
				continue
			}
			if _, ok := d.LinkHost(u.Hostname()); !ok {
				continue
			}
			fixed, err := d.FixedIssue(raw)
			if err == nil {
				return d.Name, fixed, nil
			}
			if firstErr == nil {
				name, firstErr = d.Name, err
			}
		}
	}
	if firstErr != nil {
		return name, "", firstErr
	}
	var hosts []string
	for _, d := range decls {
		for _, h := range d.LinkHosts() {
			if !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
	}
	return "", "", fmt.Errorf("%s is on %s, where yardr knows no issues (it does on %s)", raw, u.Hostname(), NamesOrNone(hosts, " and "))
}

// IssueIn is the fixed form of raw as an issue of the source of that name, for
// a URL whose source is already known (a delivery's thread). decls are the
// yard's declared sources.
func IssueIn(name, raw string, decls ...*source.Declaration) (string, error) {
	for _, d := range decls {
		if _, ok := capable(name, d, "", "", Declared.linked); ok {
			return d.FixedIssue(raw)
		}
	}
	return "", fmt.Errorf("a bead cannot link to an issue in %s (it can in %s)", firstOf(name, "an unknown source"), NamesOrNone(LinkSources(decls...), ", "))
}

// PullOf is the thread of the pull request raw names, in the form
// IssueThread returns it; "" when it names none: the URL's host is one of the
// link's, and its path matches the link's pull shape.
func (d Declared) PullOf(raw string) string {
	_, path, ok := d.D.LinkPath(raw)
	if !ok {
		return ""
	}
	thread, _ := d.D.Link.PullThreadOf(path)
	return thread
}

// PullURL is where the pull request number of repo is read: the pull
// fixed template over the repository's path and the number, on the
// primary host. "" when they are no pull request of the source's. It takes
// no URL, so a caller naming a pull request of another host of the set by
// repository and number does not resolve.
func (d Declared) PullURL(repo, number string) string {
	url, _ := d.D.Link.PullURL(repo, number)
	return url
}
