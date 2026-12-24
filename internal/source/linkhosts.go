package source

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// LinkHosts are the hosts the source's issues are linked on: link.host
// first, then the hosts of the declaration's named bases, each once, in
// sorted base-name order. base: is the API endpoint, never an
// issue host, and stays out: matching it would fix phantom issue URLs,
// two fixed forms for one issue. Nil for a source without a link.
func (d *Declaration) LinkHosts() []string {
	if d == nil || d.Link == nil || d.Link.Host == "" {
		return nil
	}
	hosts := []string{d.Link.Host}
	for _, name := range d.BaseNames() {
		u, err := url.Parse(d.Bases[name])
		if err != nil || u.Hostname() == "" {
			continue
		}
		if !slices.ContainsFunc(hosts, func(h string) bool { return strings.EqualFold(h, u.Hostname()) }) {
			hosts = append(hosts, u.Hostname())
		}
	}
	return hosts
}

// LinkHost is the one of LinkHosts that host is, lowercased as a fixed form
// has it. Matching is exact: a subdomain or a suffix of one matches nothing.
func (d *Declaration) LinkHost(host string) (string, bool) {
	for _, h := range d.LinkHosts() {
		if strings.EqualFold(h, host) {
			return strings.ToLower(h), true
		}
	}
	return "", false
}

// LinkPath is the path of the URL raw and the LinkHost it is on. ok is false
// for a URL on no host of the source's.
func (d *Declaration) LinkPath(raw string) (host, path string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", "", false
	}
	host, ok = d.LinkHost(u.Hostname())
	return host, u.Path, ok
}

// IssueURL reads raw as the URL of an issue of some source.
func IssueURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, fmt.Errorf("%q is not the URL of an issue (want https://...)", raw)
	}
	return u, nil
}

// FixedIssue is the one spelling a link to the issue raw names is stored and
// compared by: link.fixed over the groups link.issue reads from the URL's
// path, or the pull request's, for a source with a pull shape. It stands on
// the host the URL arrived on, since issues of two regions are different
// issues. What is no issue of the source is refused. It runs nothing: a link
// is made from the URL alone.
func (d *Declaration) FixedIssue(raw string) (string, error) {
	u, err := IssueURL(raw)
	if err != nil {
		return "", err
	}
	host, ok := d.LinkHost(u.Hostname())
	if !ok {
		return "", fmt.Errorf("%s is on %s, not on %s: no %s issue", raw, u.Hostname(), strings.Join(d.LinkHosts(), " and "), d.Name)
	}
	if fixed, ok := d.Link.FixedForm(u.Path); ok {
		return OnHost(fixed, host), nil
	}
	if fixed, ok := d.Link.PullFixedForm(u.Path); ok {
		return OnHost(fixed, host), nil
	}
	what := "issue"
	if d.Link.Pull != nil {
		what = "issue or pull request"
	}
	return "", fmt.Errorf("%s is no %s %s", u, d.Name, what)
}

// OnHost is fixed on host: the template's scheme, port and path kept, the
// host replaced. A fixed form already on the host comes back as it is.
func OnHost(fixed, host string) string {
	u, err := url.Parse(fixed)
	if err != nil || u.Host == host {
		return fixed
	}
	if port := u.Port(); port != "" {
		host += ":" + port
	}
	u.Host = host
	return u.String()
}
