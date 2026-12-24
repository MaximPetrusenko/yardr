// The teammate rows of the run list: an invite and a removal that each
// do the yard user, the web_jwt_users mapping and the edge member report
// as one approved operation.
// Neither is a CLI verb: the card is the only way in, and its approval is
// carried out by the yard's server after the approval's write (carry.go),
// because the edge report cannot be one write of the store. The cards
// refuse what would leave the three writes disagreeing before any of
// them is made.
package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bolt "go.etcd.io/bbolt"
)

// userInviteUse is how a refusal names the invite a run ask takes.
const userInviteUse = "yardr user invite <name> --email <address> [--role operator] [--crew-talk yes|no]"

// parseUserInvite reads the words of user invite <name> --email <address>
// [--role operator] [--crew-talk yes|no]. The address is one word, and
// member is the role it leaves out: an explicit member stores as none
// given, so two ways of typing one invite are one command. --crew-talk
// asks whether the person may write to the crew on the operator's
// subscription; absent reads as no for a member and yes for an operator,
// and each default stores as none given. An explicit no with an operator
// is refused: an operator is never marked.
func parseUserInvite(rest []string) ([]string, error) {
	args, values, err := runWords(userInviteUse, "user invite", rest, map[string]bool{"--email": true, "--role": true, "--crew-talk": true})
	if err != nil {
		return nil, err
	}
	switch {
	case len(args) != 1:
		return nil, fmt.Errorf("--run takes %s: one user, not %d words", userInviteUse, len(args))
	case len(values["--email"]) != 1:
		return nil, fmt.Errorf("--run takes %s: one --email, not %d", userInviteUse, len(values["--email"]))
	case len(values["--role"]) > 1:
		return nil, fmt.Errorf("--run takes %s: --role once, not %d times", userInviteUse, len(values["--role"]))
	case len(values["--crew-talk"]) > 1:
		return nil, fmt.Errorf("--run takes %s: --crew-talk once, not %d times", userInviteUse, len(values["--crew-talk"]))
	}
	email := strings.ToLower(values["--email"][0])
	if !strings.Contains(email, "@") || strings.ContainsAny(email, " \t\n\r") {
		return nil, fmt.Errorf("--run takes %s: %q is no address (an address has an @)", userInviteUse, values["--email"][0])
	}
	out := []string{args[0], "--email", email}
	role := RoleMember
	if len(values["--role"]) == 1 {
		switch values["--role"][0] {
		case RoleOperator:
			role = RoleOperator
			out = append(out, "--role", RoleOperator)
		case RoleMember:
		default:
			return nil, fmt.Errorf("--run takes %s: a role is %s or %s, not %q", userInviteUse, RoleMember, RoleOperator, values["--role"][0])
		}
	}
	if len(values["--crew-talk"]) == 1 {
		switch talk := values["--crew-talk"][0]; talk {
		case "yes":
			if role == RoleMember {
				out = append(out, "--crew-talk", "yes")
			}
			// An operator's default, stored as none given.
		case "no":
			if role == RoleOperator {
				return nil, fmt.Errorf("--run takes %s: --crew-talk no with --role operator is refused: an operator is never marked", userInviteUse)
			}
			// A member's default, stored as none given.
		default:
			return nil, fmt.Errorf("--run takes %s: --crew-talk is yes or no, not %q", userInviteUse, talk)
		}
	}
	return out, nil
}

// userInviteOf is the name, the address, the role and the crew-talk of a
// parsed invite: the role a member's where the command names none, and
// crew-talk whether the person may write to the crew on the operator's
// subscription, absent reading as no for a member and yes for an operator.
func userInviteOf(argv []string) (name, email, role string, crewTalk bool) {
	name, role = argv[2], RoleMember
	var filed string
	for i := 3; i+1 < len(argv); i += 2 {
		switch argv[i] {
		case "--email":
			email = argv[i+1]
		case "--role":
			role = argv[i+1]
		case "--crew-talk":
			filed = argv[i+1]
		}
	}
	return name, email, role, role == RoleOperator || filed == "yes"
}

// settingValue is the value stored for key, "" where it is unset.
func (w *wtx) settingValue(key string) string {
	var v string
	_, _ = get(w.Tx, bSettings, key, &v)
	return v
}

// webJWTUsers is the standing web_jwt_users mapping and its stored
// value: an empty mapping and "" where the setting is unset.
func (w *wtx) webJWTUsers() (map[string]string, string, error) {
	raw := w.settingValue(WebJWTUsersSetting)
	if raw == "" {
		return map[string]string{}, raw, nil
	}
	m, err := ParseWebJWTUsers(raw)
	return m, raw, err
}

// formatWebJWTUsers is a web_jwt_users mapping as the setting holds it:
// email=user pairs in address order, separated by commas.
func formatWebJWTUsers(m map[string]string) string {
	emails := make([]string, 0, len(m))
	for email := range m {
		emails = append(emails, email)
	}
	slices.Sort(emails)
	pairs := make([]string, 0, len(emails))
	for _, email := range emails {
		pairs = append(pairs, email+"="+m[email])
	}
	return strings.Join(pairs, ",")
}

// mappedEmails are the addresses the mapping maps to user, in order.
func mappedEmails(m map[string]string, user string) []string {
	var out []string
	for email, u := range m {
		if u == user {
			out = append(out, email)
		}
	}
	slices.Sort(out)
	return out
}

// userInviteCard is the card of user invite: who would be made or kept,
// as what, and where it is reported. A plain user who stands already (one
// the mapping names under no address) is taken as they stand: the card
// changes neither their role nor their mark, and refuses an invite that
// would. It refuses, before any write, a crew member's name, an address
// the mapping already maps to anyone (never re-pointed), a user the
// mapping already names (invited already), and a yard with no edge to
// report to.
func (w *wtx) userInviteCard(argv []string, asking bool) (AskRun, error) {
	name, email, role, crewTalk := userInviteOf(argv)
	if err := checkNewName(w.Tx, name); err != nil {
		return AskRun{}, err
	}
	var stood *User
	if w.Bucket(bUsers).Get([]byte(name)) != nil {
		u, err := getUser(w.Tx, name)
		if err != nil {
			return AskRun{}, err
		}
		stood = u
	} else if err := refuseTaken(w.Tx, name); err != nil && asking {
		return AskRun{}, err // At approval userInviteStale speaks first, then runUserInvite.
	}
	mapping, raw, err := w.webJWTUsers()
	if err != nil {
		return AskRun{}, fmt.Errorf("%s: %w", WebJWTUsersSetting, err)
	}
	if other, taken := mapping[strings.ToLower(email)]; taken {
		return AskRun{}, fmt.Errorf("email %s is mapped to %s in %s already, and an invite never re-points it: remove that mapping's user first if %s is to act as %s", email, other, WebJWTUsersSetting, email, name)
	}
	if asking && stood != nil {
		if err := inviteKeeps(stood, mapping, role, crewTalk); err != nil {
			return AskRun{}, err
		}
	}
	edge, connected, err := EdgeOf(map[string]string{EdgeSetting: w.settingValue(EdgeSetting)})
	if err != nil {
		return AskRun{}, err
	}
	if !connected {
		return AskRun{}, fmt.Errorf("this yard is connected to no edge (the %s setting names none), so an invite has nowhere to report the membership: connect the yard to its edge first (yardr edge connect)", EdgeSetting)
	}
	// A new name's sentence is the one cards kept before a standing user
	// could be invited, so a card filed then is not stale for its words.
	makes := fmt.Sprintf("adds the user %s with the role %s, and maps %s to %s in %s: signed in at the edge as %s, they act as %s.", name, role, email, name, WebJWTUsersSetting, email, name)
	if stood != nil {
		mark := "not marked own-login-only"
		if stood.OwnLoginOnly {
			mark = "marked own-login-only"
		}
		devices := keys(w.Tx, bDevices, name+"\x00")
		makes = fmt.Sprintf("keeps the user %s, who stands already, as they stand: their role %s, %s, their %s, settings, inbox and groups are kept and nothing of them is changed; it maps %s to %s in %s: signed in at the edge as %s, they act as %s.", name, stood.RoleOf(), mark, countNoun(len(devices), "device"), email, name, WebJWTUsersSetting, email, name)
	}
	groups, routes, _, _, crew, err := w.loginYard()
	if err != nil {
		return AskRun{}, err
	}
	does := []string{
		makes,
		fmt.Sprintf("reports the invite to the edge for the yard %s/%s (member add): until the report lands the card reads as not yet at the edge, and nobody is admitted meanwhile.", edge.Handle, edge.Name),
		"the edge mails this email a link to set a password unless an account there holds it already, and the result says which; they then sign in, and nothing the operator holds admits them.",
	}
	if !crewTalk {
		does = append(does, fmt.Sprintf("%s can write to no crew member on the operator's subscription. They are marked own-login-only; each crew member serves them only where its for= allows them and their env with it stands.", name))
	} else {
		if served := inviteServedCrew(name, crew); len(served) == 0 {
			does = append(does, fmt.Sprintf("%s can write to none of the crew.", name))
		} else {
			does = append(does, fmt.Sprintf("%s can write to %s. Their answers spend the operator's subscription until %s has a login of their own.", name, strings.Join(served, " and "), name))
		}
		does = append(does, "They are not marked own-login-only.")
	}
	does = append(does, fmt.Sprintf("what %s tells the crew is shared: its journal and memories are open to everyone in the yard.", name))
	spend, hasRoute, err := w.inviteBeadsSpend(name, groups, routes)
	if err != nil {
		return AskRun{}, err
	}
	if spend {
		does = append(does, fmt.Sprintf("%s's beads build on the operator's accounts on the routes that take them.", name))
	} else if hasRoute {
		does = append(does, fmt.Sprintf("%s's beads may be routed, but they do not build on the operator's accounts.", name))
	} else {
		does = append(does, fmt.Sprintf("%s's beads wait, since no route takes them.", name))
	}
	web := "gets no web view: the edge refuses a member, and they come in by a paired device."
	if w.settingValue(HostedSetting) == "true" {
		web = "signs in to this yard's web view, which shows them what a member may read, and pairs their first device there."
	}
	does = append(does, inviteMoves(name, groups), name+" "+web)
	if role == RoleOperator {
		does = append(does, fmt.Sprintf("the user %s can approve and administer this yard: they hold the operator role, not only a member's.", name))
	}
	if stood != nil {
		does = append(does, fmt.Sprintf("undoing this invite later (yardr user uninvite %s) removes the user %s whole, their devices with them, as it removes any invitee: not only the mapping.", name, name))
	}
	return AskRun{
		Argv:   argv,
		Does:   does,
		Back:   runCommandLine([]string{"user", "uninvite", name}),
		BackBy: "only the operator",
		Seen: map[string]string{
			"user " + name:  userInviteSeen(name, stood),
			"web_jwt_users": seen(raw),
			"edge":          seen(edge.Handle, edge.Name, edge.URL),
		},
	}, nil
}

// userInviteSeen is what an invite card keeps of the user standing under
// its name: their role, their mark and when and by whom they were made,
// or that none stands. The value for a new name is the one cards kept
// before a standing user could be invited, so a card filed then compares.
func userInviteSeen(name string, u *User) string {
	if u == nil {
		return seen("no user", name)
	}
	return seen("user", u.RoleOf(), u.OwnLoginOnly, u.CreatedAt, u.CreatedBy)
}

// InviteStood is the invite card's record of the user it was written for
// as they stood, "" for a new name or no invite card: the carrier takes a
// standing user only where the approved card was written for one.
func InviteStood(was *AskRun) string {
	if was == nil || len(was.Argv) < 3 || was.Argv[0] != "user" || was.Argv[1] != "invite" {
		return ""
	}
	name := was.Argv[2]
	if v := was.Seen["user "+name]; v != seen("no user", name) {
		return v
	}
	return ""
}

// inviteKeeps refuses the invite of the standing user u that would do more
// than map an address to them: one the mapping already names (invited
// already), and an invite whose role or crew-talk answer differs from
// what stands, since the card changes neither and the user set card
// does.
func inviteKeeps(u *User, mapping map[string]string, role string, crewTalk bool) error {
	if emails := mappedEmails(mapping, u.Name); len(emails) > 0 {
		return fmt.Errorf("user %s is invited already: %s maps %s to them, and an invite maps an address only to a plain user: uninvite them first (yardr user uninvite %s)", u.Name, WebJWTUsersSetting, strings.Join(emails, ", "), u.Name)
	}
	if u.RoleOf() != role {
		return fmt.Errorf("user %s stands as a %s, and an invite keeps a standing user's role: invite them as a %s, or change the role first (yardr user set %s role=%s)", u.Name, u.RoleOf(), u.RoleOf(), u.Name, role)
	}
	if role == RoleMember && u.OwnLoginOnly == crewTalk {
		if u.OwnLoginOnly {
			return fmt.Errorf("user %s is marked own-login-only, and an invite keeps a standing user's mark: invite them without --crew-talk yes, or lift the mark first (yardr user set %s own_login_only=no)", u.Name, u.Name)
		}
		return fmt.Errorf("user %s is not marked own-login-only, and an invite keeps a standing user's mark: invite them with --crew-talk yes, or mark them first (yardr user set %s own_login_only=yes)", u.Name, u.Name)
	}
	return nil
}

// inviteServedCrew are the crew members serving name, in crew's order.
// Serves is the same predicate the write gate uses, so a for= that already
// names the invited person counts as serving them. Asked unmarked: they have
// no record yet, and only members carry the mark.
func inviteServedCrew(name string, crew []CrewMember) (out []string) {
	for _, r := range crew {
		if r.Serves(name, false) {
			out = append(out, r.Name)
		}
	}
	return out
}

// inviteMoves words which people groups let name move the beads that wait
// with them, as checkMembers does: a group with no members lets anyone. A
// siding and an outside group offer their beads to nobody (parkedBead).
func inviteMoves(name string, groups []Group) string {
	var moves, open []string
	for _, g := range groups {
		if _, siding := SidingOf(g); g.Runner != "manual" || siding || OutsideGroup(g) || len(g.Members) > 0 && !slices.Contains(g.Members, name) {
			continue
		}
		moves = append(moves, g.Name)
		if len(g.Members) == 0 {
			open = append(open, g.Name)
		}
	}
	if len(moves) == 0 {
		return name + " can move no bead that waits with people."
	}
	noun, anyone := "groups", ""
	if len(moves) == 1 {
		noun = "group"
	}
	if len(open) == 1 {
		anyone = fmt.Sprintf(": %s names no members, which means anyone", open[0])
	} else if len(open) > 1 {
		anyone = fmt.Sprintf(": %s name no members, which means anyone", strings.Join(open, " and "))
	}
	return fmt.Sprintf("%s can move beads that wait with the people %s %s, and answer their cards%s.", name, noun, strings.Join(moves, " and "), anyone)
}

// inviteBeadsSpend reports whether any route would take name's beads to
// a first group that starts agents on the operator's login: the route
// takes them (MatchesOriginator), and the first group declares no
// login_for for them (IsPersonalRoute false), so their beads build on
// the operator's accounts. It also reports whether any route takes the
// name's beads at all, since a route to a group that starts no agents or
// a personal route does not spend the operator's subscription.
func (w *wtx) inviteBeadsSpend(name string, groups []Group, routes []Route) (spend, hasRoute bool, err error) {
	operator, err := operatorIn(w.Tx)
	if err != nil {
		return false, false, err
	}
	byName := map[string]Group{}
	for _, g := range groups {
		byName[g.Name] = g
	}
	def := w.settingValue(DefaultKindSetting)
	for _, r := range routes {
		if !r.MatchesOriginator(name, operator) {
			continue
		}
		hasRoute = true
		if IsPersonalRoute(r, byName, name, operator) {
			continue
		}
		if g, ok := byName[r.Worker()]; ok && g.StartsAgents(def) {
			return true, true, nil
		}
	}
	return false, hasRoute, nil
}

// userInviteStale says why an invite approval is refused: the user, the
// mapping or the edge it was carded against stands otherwise now. A user
// added since under a new name's card is never taken over, and a standing
// user changed or removed since is not the one the card kept.
func (w *wtx) userInviteStale(seq uint64, was, now AskRun) error {
	name, email, _, _ := userInviteOf(was.Argv)
	if key := "user " + name; was.Seen[key] != now.Seen[key] {
		none := seen("no user", name)
		switch {
		case was.Seen[key] == none:
			e := lastEvent(w.Tx, "user_added", naming("user", name))
			return fmt.Errorf("ask %d was written when there was no user %s: one was added since%s, and an invite written for a new name never takes over a user. %s", seq, name, since(e), nothingRan)
		case now.Seen[key] == none:
			return fmt.Errorf("ask %d was written to keep the user %s as they stood: they were removed since. %s", seq, name, nothingRan)
		default:
			return fmt.Errorf("ask %d was written to keep the user %s as they stood: their role or own-login-only mark changed since, or they were removed and added again. %s", seq, name, nothingRan)
		}
	}
	if was.Seen["web_jwt_users"] != now.Seen["web_jwt_users"] {
		return fmt.Errorf("ask %d was written when %s did not map %s to %s: the mapping was changed since. %s", seq, WebJWTUsersSetting, email, name, nothingRan)
	}
	if was.Seen["edge"] != now.Seen["edge"] {
		return fmt.Errorf("ask %d was written for another edge than the one this yard is connected to now: the edge it reports to changed since. %s", seq, nothingRan)
	}
	return staleCard(seq, was, now)
}

// runUserInvite records an invite approval as to be carried out: the
// user, the mapping and the edge report are the server's, after this
// write, and nothing of them is written here.
func runUserInvite(ctx context.Context, w *wtx, argv []string, actor string, by *approvedOn) (string, error) {
	if err := w.may(ctx, actor, ActAddUser, Object{Kind: KindUser, Name: argv[2], Ask: Askable}); err != nil {
		return "", err
	}
	_, _, role, _ := userInviteOf(argv)
	if role == RoleOperator {
		if err := w.may(ctx, actor, ActChangeRole, Object{Kind: KindUser, Name: argv[2]}); err != nil {
			return "", err
		}
	}
	if err := refuseTaken(w.Tx, argv[2]); err != nil && w.Bucket(bUsers).Get([]byte(argv[2])) == nil {
		return "", err
	}
	return CarryPending, nil
}

// parseUserUninvite reads the words of user uninvite <name>.
func parseUserUninvite(rest []string) ([]string, error) {
	const use = "yardr user uninvite <name>"
	if len(rest) != 1 {
		return nil, fmt.Errorf("--run takes %s: one user, not %d words", use, len(rest))
	}
	return []string{rest[0]}, nil
}

// userUninviteCard is the card of user uninvite: whose membership goes,
// at the edge first and then here. It refuses a user who is not found,
// whom keepsOperator protects, and whose name no web_jwt_users entry
// maps (a plain user, whose removal is user rm's).
func (w *wtx) userUninviteCard(argv []string, asking bool) (AskRun, error) {
	name := argv[2]
	u, err := getUser(w.Tx, name)
	if err != nil {
		return AskRun{}, err
	}
	if err := keepsOperator(w.Tx, u, "removed"); err != nil {
		return AskRun{}, err
	}
	mapping, _, err := w.webJWTUsers()
	if err != nil {
		return AskRun{}, fmt.Errorf("%s: %w", WebJWTUsersSetting, err)
	}
	emails := mappedEmails(mapping, name)
	if len(emails) == 0 {
		return AskRun{}, fmt.Errorf("user %s is no teammate: no entry of %s maps an address to them, so there is no membership to report the removal of (a plain user is removed with yardr user rm %s)", name, WebJWTUsersSetting, name)
	}
	devices, free := keys(w.Tx, bDevices, name+"\x00"), freeName(w.Tx, name)
	does := []string{
		fmt.Sprintf("reports the removal to the edge first (member remove for %s): from then on that sign-in is admitted to this yard no more.", strings.Join(emails, ", ")),
		fmt.Sprintf("removes the user %s: their %s and %s go, and what waited to be told them; the mail stays in the log.", name, countNoun(len(u.Subscriptions), "subscription"), countNoun(len(devices), "device")),
		fmt.Sprintf("removes %s from %s, so the address maps to nobody from then on.", strings.Join(emails, ", "), WebJWTUsersSetting),
		"if the edge cannot be reached the user and the mapping still go, and the report is retried until it lands: meanwhile they act as nobody here.",
		"their open beads, the open questions put to them and the groups that name them stay as they are: the result lists them, to be handed on by hand.",
		fmt.Sprintf("the name %s is not given again: undoing this brings the person in as a new user, %s.", name, free),
	}
	back := []string{"user", "invite", free, "--email", emails[0]}
	if u.IsOperator() {
		back = append(back, "--role", RoleOperator)
	}
	return AskRun{
		Argv:   argv,
		Does:   does,
		Back:   runCommandLine(back),
		BackBy: "only the operator",
		Seen: map[string]string{
			"user " + name:          seen(u.CreatedAt, u.CreatedBy),
			"web_jwt_users " + name: seen(emails),
		},
	}, nil
}

// userUninviteStale says why a removal approval is refused: the user was
// removed and added again since, or the mapping entry it reports stands
// otherwise now.
func (w *wtx) userUninviteStale(seq uint64, was, now AskRun) error {
	name := was.Argv[2]
	if key := "user " + name; was.Seen[key] != now.Seen[key] {
		e := lastEvent(w.Tx, "user_added", naming("user", name))
		return fmt.Errorf("ask %d was written when the user %s was another: they were removed and added again since%s. %s", seq, name, since(e), nothingRan)
	}
	if key := "web_jwt_users " + name; was.Seen[key] != now.Seen[key] {
		return fmt.Errorf("ask %d was written when another address of %s mapped to %s: the mapping was changed since. %s", seq, WebJWTUsersSetting, name, nothingRan)
	}
	return staleCard(seq, was, now)
}

// runUserUninvite records a removal approval as to be carried out, as
// runUserInvite does: the edge report and the removal are the server's.
func runUserUninvite(ctx context.Context, w *wtx, argv []string, actor string, by *approvedOn) (string, error) {
	if err := w.may(ctx, actor, ActRemoveUser, Object{Kind: KindUser, Name: argv[2], Ask: Askable}); err != nil {
		return "", err
	}
	return CarryPending, nil
}

// teammateEmails are the addresses a teammate carry reports, as the
// yard stands in w: an invite's own address, and a removal's the
// addresses the mapping maps to its user.
func teammateEmails(w *wtx, argv []string) []string {
	if len(argv) < 3 || argv[0] != "user" {
		return nil
	}
	switch argv[1] {
	case "invite":
		_, email, _, _ := userInviteOf(argv)
		if email == "" {
			return nil
		}
		return []string{email}
	case "uninvite":
		mapping, _, err := w.webJWTUsers()
		if err != nil {
			return nil
		}
		return mappedEmails(mapping, argv[2])
	}
	return nil
}

// inviteTeammate makes an approved invite's yard writes in one write:
// the user with its role and its mark, then the invited address mapped
// to them. It is the carrier's first steps, and a carrying out taken up
// again finds each already standing and writes none again: a user
// standing with another role, or an address mapped to another user,
// refuses whole.
func (w *wtx) inviteTeammate(ctx context.Context, name, email, role string, crewTalk bool, actor string) error {
	if w.Bucket(bUsers).Get([]byte(name)) == nil {
		u, err := w.insertUser(ctx, name, actor, nil)
		if err != nil {
			return err
		}
		if role == RoleOperator && !u.IsOperator() {
			if _, err := w.setUser(ctx, name, []string{UserRole}, map[string]string{UserRole: RoleOperator}, actor, nil); err != nil {
				return err
			}
		}
		// The card's permission answer, kept as the store's restriction:
		// a member invited without crew-talk is marked own-login-only.
		// No gate: the invite's approval authorizes the mark with the user.
		if role == RoleMember && !crewTalk {
			u.OwnLoginOnly = true
			if err := put(w.Tx, bUsers, name, u); err != nil {
				return err
			}
			if err := w.event("", "user_set", actor, map[string]any{"user": name, UserOwnLoginOnly: "yes"}); err != nil {
				return err
			}
		}
	} else {
		u, err := getUser(w.Tx, name)
		if err != nil {
			return err
		}
		if u.RoleOf() != role {
			return fmt.Errorf("user %s stands as a %s, not the %s the invite approved", name, u.RoleOf(), role)
		}
	}
	mapping, _, err := w.webJWTUsers()
	if err != nil {
		return fmt.Errorf("%s: %w", WebJWTUsersSetting, err)
	}
	low := strings.ToLower(email)
	switch mapping[low] {
	case name:
		return nil
	case "":
		mapping[low] = name
		return w.setSetting(ctx, WebJWTUsersSetting, formatWebJWTUsers(mapping), true, actor, nil)
	default:
		return fmt.Errorf("email %s is mapped to %s in %s already, and an invite never re-points it", email, mapping[low], WebJWTUsersSetting)
	}
}

// WriteInvite is inviteTeammate as its own write, for the server that
// carries an approved invite out.
func (s *Store) WriteInvite(ctx context.Context, name, email, role string, crewTalk bool, actor string) error {
	return s.write(func(w *wtx) error { return w.inviteTeammate(ctx, name, email, role, crewTalk, actor) })
}

// keepsTeammate refuses user rm for a teammate of a yard connected to an
// edge: their membership there would stand, and userUninviteCard takes no
// removal of a user who is gone here.
func (w *wtx) keepsTeammate(name string) error {
	if _, connected, err := EdgeOf(map[string]string{EdgeSetting: w.settingValue(EdgeSetting)}); err != nil || !connected {
		return err
	}
	mapping, _, err := w.webJWTUsers()
	if err != nil {
		return fmt.Errorf("user %s is not removed: %s: %w", name, WebJWTUsersSetting, err)
	}
	if emails := mappedEmails(mapping, name); len(emails) > 0 {
		return fmt.Errorf("user %s is a teammate: %s maps %s to them and this yard is connected to an edge, which user rm does not tell. Remove them with the run ask \"user uninvite %s\" (yardr bead ask), which an operator approves", name, WebJWTUsersSetting, strings.Join(emails, ", "), name)
	}
	return nil
}

// removeTeammate makes an approved removal's yard writes in one write:
// the user, with everything deleteUser drops, their mapping entries among
// it. Where no such user stands, an entry that still names them goes alone.
// A carrying out taken up again, after the report it owed lands, finds
// both gone and writes nothing.
func (w *wtx) removeTeammate(ctx context.Context, name string, actor string) error {
	if w.Bucket(bUsers).Get([]byte(name)) != nil {
		return w.deleteUser(ctx, name, actor, true)
	}
	return w.dropMapping(ctx, name, actor)
}

// dropMapping takes every address that maps to name out of web_jwt_users:
// who signed in as its holder must not act as whoever has the name next,
// a crew member say. It writes the setting only where an entry was there.
func (w *wtx) dropMapping(ctx context.Context, name, actor string) error {
	mapping, _, err := w.webJWTUsers()
	if err != nil {
		return fmt.Errorf("%s: %w", WebJWTUsersSetting, err)
	}
	emails := mappedEmails(mapping, name)
	if len(emails) == 0 {
		return nil
	}
	for _, email := range emails {
		delete(mapping, email)
	}
	return w.setSetting(ctx, WebJWTUsersSetting, formatWebJWTUsers(mapping), true, actor, nil)
}

// RemoveTeammate is removeTeammate as its own write, for the server
// that carries an approved removal out.
func (s *Store) RemoveTeammate(ctx context.Context, name, actor string) error {
	return s.write(func(w *wtx) error { return w.removeTeammate(ctx, name, actor) })
}

// TeammateEmails are the addresses the standing mapping maps to user,
// for a carrier that holds no record of them.
func (s *Store) TeammateEmails(ctx context.Context, user string) (out []string, err error) {
	err = s.read(func(tx *bolt.Tx) error {
		mapping, _, err := (&wtx{Tx: tx, store: s}).webJWTUsers()
		out = mappedEmails(mapping, user)
		return err
	})
	return out, err
}

// claimedTeammateCarry reads a teammate carrying record and holds it to
// the boot that owns its current claim, as claimedSetupCarry does.
func (w *wtx) claimedTeammateCarry(bead string, ask uint64, boot string) (*Carry, error) {
	var rec Carry
	ok, err := get(w.Tx, bCarry, carryKey(bead, ask), &rec)
	if err != nil {
		return nil, err
	}
	if !ok || rec.State != CarryClaimed || rec.Boot != boot || len(rec.Argv) < 3 || rec.Argv[0] != "user" ||
		rec.Argv[1] != "invite" && rec.Argv[1] != "uninvite" {
		return nil, fmt.Errorf("teammate ask %d on %s is not claimed by this server", ask, bead)
	}
	return &rec, nil
}

// CarryInvite makes the yard writes of the claimed invite bead/ask once,
// for the server that carries it out, and records that it made them in
// the same write. The first time, the approved card's own Seen says
// whether it was written for a standing user: if not, a user standing
// under the name was added since the approval and is never taken over;
// if so, the user must stand as the card kept them, with no address
// mapped to them since. Taken up again while its report is owed, it
// writes nothing and holds the user and the mapping to what it made:
// where the operator removed either since, the invite is undone at the
// yard and its report must not admit anyone. The guard holds the role
// and the mapping, not the mark: the edge report carries membership.
func (s *Store) CarryInvite(ctx context.Context, bead string, ask uint64, boot, name, email, role string, crewTalk bool, actor string) error {
	return s.write(func(w *wtx) error {
		rec, err := w.claimedTeammateCarry(bead, ask, boot)
		if err != nil {
			return err
		}
		if rec.TeammateWritten {
			u, err := getUser(w.Tx, name)
			if err != nil || u.RoleOf() != role {
				return fmt.Errorf("user %s no longer stands as the %s the invite made: it was changed or removed since, so the invite is not reported", name, role)
			}
			mapping, _, err := w.webJWTUsers()
			if err != nil {
				return fmt.Errorf("%s: %w", WebJWTUsersSetting, err)
			}
			if mapping[strings.ToLower(email)] != name {
				return fmt.Errorf("%s no longer maps %s to %s: it was changed since, so the invite is not reported", WebJWTUsersSetting, email, name)
			}
			return nil
		}
		row, err := w.loadBead(bead)
		if err != nil {
			return err
		}
		notes, err := beadNotes(w.Tx, row.UUID)
		card, ferr := findAsk(row.ID, notes, ask, now())
		if err != nil || ferr != nil {
			return errors.Join(err, ferr)
		}
		stood := InviteStood(card.Ask.Run)
		if u, err := getUser(w.Tx, name); stood == "" && err == nil {
			return fmt.Errorf("%w: there is a user %s already, added since the invite was approved", ErrConflict, name)
		} else if stood != "" && userInviteSeen(name, u) != stood {
			return fmt.Errorf("user %s no longer stands as the invite was approved to keep them: they were changed or removed since, so nothing is written or reported", name)
		} else if mapping, _, err := w.webJWTUsers(); err == nil && u != nil && stood != "" {
			if err := inviteKeeps(u, mapping, role, crewTalk); err != nil {
				return fmt.Errorf("%w, so nothing is written or reported", err)
			}
		}
		if err := w.inviteTeammate(ctx, name, email, role, crewTalk, actor); err != nil {
			return err
		}
		rec.TeammateWritten = true
		return put(w.Tx, bCarry, carryKey(bead, ask), rec)
	})
}

// CarryUninvite makes the yard writes of the claimed removal bead/ask
// once, and records that it made them in the same write. Taken up again
// while its report is owed it writes nothing: a user added since under
// the same name is not the one the removal was approved for.
func (s *Store) CarryUninvite(ctx context.Context, bead string, ask uint64, boot, name, actor string) error {
	return s.write(func(w *wtx) error {
		rec, err := w.claimedTeammateCarry(bead, ask, boot)
		if err != nil {
			return err
		}
		if rec.TeammateWritten {
			return nil
		}
		if err := w.removeTeammate(ctx, name, actor); err != nil {
			return err
		}
		rec.TeammateWritten = true
		return put(w.Tx, bCarry, carryKey(bead, ask), rec)
	})
}

// teammateRetryFirst and teammateRetryCap bound the pause of an owed
// teammate report the edge refused with ask again later: a minute after
// the first such refusal, doubling each time the edge says it again, at
// most 15 minutes. The edge's answer carries no retry time of its own,
// so the yard waits its own out.
const (
	teammateRetryFirst = time.Minute
	teammateRetryCap   = 15 * time.Minute
)

// DeferTeammateCarry records that the claimed teammate report bead/ask
// was refused with ask again later, in the edge's words: the report stays
// owed, and the record keeps the words with the next time it may be
// tried. ClaimCarry hands the record out again once that time passes;
// landing clears the wait with the words.
func (s *Store) DeferTeammateCarry(ctx context.Context, bead string, ask uint64, boot, words string) error {
	return s.write(func(w *wtx) error {
		rec, err := w.claimedTeammateCarry(bead, ask, boot)
		if err != nil {
			return err
		}
		rec.Defers++
		pause := teammateRetryFirst
		for n := rec.Defers; n > 1 && pause < teammateRetryCap; n-- {
			pause *= 2
		}
		if pause > teammateRetryCap {
			pause = teammateRetryCap
		}
		rec.RetryAfter = now().Add(pause)
		rec.Result = words
		if err := w.updateCarryAnswer(bead, ask, func(ran *AskRan) {
			ran.PendingReason = words
		}); err != nil {
			return err
		}
		return put(w.Tx, bCarry, carryKey(bead, ask), rec)
	})
}
