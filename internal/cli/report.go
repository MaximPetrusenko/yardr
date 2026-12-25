package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/limits"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/web"
)

// yardReport is what yardr report prints. The weeks are counted from the
// beads, which stay, and all else from the event log, which is pruned: LogFrom
// is where it starts. Slowest is the stage with the longest median wait, ""
// where none was waited in often enough to say.
type yardReport struct {
	Depot   string         `json:"depot"`
	Since   time.Time      `json:"since"`
	Until   time.Time      `json:"until"`
	LogFrom *time.Time     `json:"log_from"`
	Weeks   []reportWeek   `json:"weeks"`
	Stages  []*reportStage `json:"stages"`
	Usage   []*reportUsage `json:"usage"`
	Slowest string         `json:"slowest"`
	Waiting []reportWait   `json:"waiting"`
}

// reportWeek is a calendar week, or the part of one the window covers.
type reportWeek struct {
	From       time.Time `json:"from"`
	To         time.Time `json:"to"`
	Whole      bool      `json:"whole"`
	Finished   int       `json:"finished"`
	Unfinished int       `json:"closed_unfinished"`
}

// reportMedian is a median, nil without samples, and how many it rests on.
type reportMedian struct {
	Seconds *int `json:"seconds"`
	Samples int  `json:"samples"`
}

func medianOf(ds []time.Duration) reportMedian {
	if len(ds) == 0 {
		return reportMedian{}
	}
	s := int(store.MedianDuration(ds).Seconds())
	return reportMedian{&s, len(ds)}
}

func (m reportMedian) String() string {
	if m.Seconds == nil {
		return "-"
	}
	return fmt.Sprintf("%s (%d)", limits.Span(time.Duration(*m.Seconds)*time.Second), m.Samples)
}

// reportStage is one stage, over every flow that has one of its name.
type reportStage struct {
	Stage    string       `json:"stage"`
	Wait     reportMedian `json:"wait"`
	Work     reportMedian `json:"work"`
	Waiting  int          `json:"waiting_now"`
	Beads    int          `json:"beads"`
	SentBack int          `json:"sent_back"`
	Sessions int          `json:"sessions"`
	Failed   int          `json:"failed_sessions"`

	waits, works []time.Duration
	beads        map[string]bool
	shelf        bool
}

// reportUsage is one group's agent sessions on one model, or a crew member's.
// PerBead is over the Counted beads, closed and with every session read in
// full, and Tokens nil where no session was counted: unknown, not nothing.
type reportUsage struct {
	Group     string `json:"group"`
	Model     string `json:"model"`
	Crew      bool   `json:"crew"`
	Beads     int    `json:"beads"`
	PerBead   *int   `json:"tokens_per_bead"`
	Counted   int    `json:"counted_beads"`
	Tokens    *int   `json:"tokens"`
	Partial   bool   `json:"partial"`
	Sessions  int    `json:"sessions"`
	Uncounted int    `json:"uncounted_sessions"`

	beads  map[string]bool
	tokens map[string]int // by bead, from before the window too; -1 where not known in full
}

// add counts a session of bead. One from before the window counts only towards
// what the bead took.
func (r *reportUsage) add(bead string, u routeSessionUsage, counts bool) {
	n := newTokens(u.usage)
	if u.missing != "" || u.partial || r.tokens[bead] < 0 {
		r.tokens[bead] = -1
	} else {
		r.tokens[bead] += n
	}
	if !counts {
		return
	}
	r.beads[bead] = true
	r.Sessions++
	if u.missing != "" {
		r.Uncounted++
		return
	}
	if r.Tokens != nil {
		n += *r.Tokens
	}
	r.Tokens, r.Partial = &n, r.Partial || u.partial
}

// reportWait is a bead that waits to be taken.
type reportWait struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	Stage string    `json:"stage"`
	Since time.Time `json:"since"`
}

// reportYard is the yard as it stands, which the events are read against.
type reportYard struct {
	depot  string                 // the one depot asked for, "" for the yard
	beads  map[string]store.Bead  // the work, by handle
	flows  map[string]*store.Flow // by the bead's handle, none where no flow governs it
	groups map[string]store.Group
	people map[string]store.Group    // the manual group an open bead is with or goes to
	stays  map[string]store.BeadStay // when an open bead came to its stage
}

// shelf reports whether b lies in stage by intent, and not because the line is
// slow: the rule by which the yard leaves it out of what waits for a person.
func (y reportYard) shelf(b store.Bead, stage string, g store.Group) bool {
	_, siding := store.SidingOf(g)
	f := y.flows[b.ID]
	return siding || store.QueueGroup(g) || store.OutsideGroup(g) || g.Runner == "manual" && f != nil && f.Stages[0] == stage
}

// reportTrail is where the log has a bead after one event of it. A bead is in
// one stage at a time, so one clock of its wait does. in is whether the log
// says how long it has been there, and session who has it.
type reportTrail struct {
	stage, session    string
	in, held, blocked bool
	last              time.Time
	wait              time.Duration
	visited           []string
}

func (t *reportTrail) ready() bool { return t.in && !t.held && !t.blocked && t.session == "" }

// summarizeYard counts the report from the events, oldest first, and the yard
// as it stands at now.
func summarizeYard(evs []store.Event, y reportYard, since, now time.Time) *yardReport {
	rep := &yardReport{Depot: y.depot, Since: since, Until: now, Weeks: y.weeks(since, now), Stages: []*reportStage{}, Usage: []*reportUsage{}}
	stages, uses, trails := map[string]*reportStage{}, map[string]*reportUsage{}, map[string]*reportTrail{}
	in := func(stage string) *reportStage {
		if stages[stage] == nil {
			stages[stage] = &reportStage{Stage: stage, beads: map[string]bool{}}
			rep.Stages = append(rep.Stages, stages[stage])
		}
		return stages[stage]
	}
	for _, id := range slices.Sorted(maps.Keys(y.flows)) {
		for _, s := range y.flows[id].TravelOrder() {
			in(s) // so that the stages stand in the order work travels them
		}
	}
	use := func(group, model string, crew bool) *reportUsage {
		key := fmt.Sprint(crew, "\x00", group, "\x00", model)
		if uses[key] == nil {
			uses[key] = &reportUsage{Group: group, Model: model, Crew: crew, beads: map[string]bool{}, tokens: map[string]int{}}
		}
		return uses[key]
	}
	// Two things show only backwards. An aborted session is a start the runtime
	// could not make, unless it had started: then the yard was stopped under it.
	// And a bead filed with its blockers was blocked at first, which no event says.
	unborn, blocked := map[any]bool{}, map[string]bool{}
	for id, b := range y.beads {
		blocked[id] = len(b.WaitsOn) > 0
	}
	for _, e := range slices.Backward(evs) {
		switch e.Kind {
		case "session_aborted", "started":
			unborn[e.Data["session"]] = e.Kind == "session_aborted"
		case "unblocked", "reblocked":
			blocked[deref(e.Bead)] = e.Kind == "unblocked"
		}
	}
	// By session: what it used, the model of an agent's, when it first failed.
	usage, models, failed := map[string]routeSessionUsage{}, map[string]string{}, map[string]uint64{}
	var claims []store.ETABuildClaim
	var exits []store.ETABuildExit
	for _, e := range evs {
		// A crew member's standing block outlives the pruning of the log
		// around it, so it does not say where the log starts.
		if rep.LogFrom == nil && store.EventKind(e.Kind) != "crew_blocked" {
			rep.LogFrom = &e.At
		}
		counts := !e.At.Before(since)
		word := func(key string) string { s, _ := e.Data[key].(string); return s }
		group, session, stage := word("group"), word("session"), word("stage")
		if u, ok := usageOf(e.Data); ok && e.Kind != "crew_usage" {
			usage[session] = u
		} else if ok && y.depot == "" { // the crew works for no one depot
			use(word("member"), "", true).add("", u, counts)
		}
		b, ok := y.beads[deref(e.Bead)]
		if !ok {
			continue
		}
		t := trails[b.ID]
		if t == nil {
			t = &reportTrail{blocked: blocked[b.ID]}
			trails[b.ID] = t
		}
		if t.ready() {
			t.wait += e.At.Sub(t.last)
		}
		t.last = e.At
		enter := func(stage string) {
			t.stage, t.session, t.in, t.wait = stage, "", stage != "", 0
			// Nobody works at the end of a flow.
			if f := y.flows[b.ID]; counts && t.in && (f == nil || !f.IsTerminal(stage)) {
				in(stage).beads[b.ID] = true
			}
		}
		// A wait that ends in the window counts whole.
		endWait := func() {
			if counts && t.in && t.session == "" {
				in(t.stage).waits = append(in(t.stage).waits, t.wait)
			}
			t.wait = 0
		}
		if _, seen := failed[session]; !seen && session != "" && store.IsETAFailedKind(e.Kind) {
			failed[session] = e.Seq
		}
		switch e.Kind {
		case "created":
			enter(stage)
		case "reopened":
			enter(t.stage)
		case "closed":
			t.in = false
		case "held", "unheld":
			t.held, t.session = e.Kind == "held", ""
		case "reblocked", "unblocked":
			t.blocked = e.Kind == "reblocked"
		case "released":
			t.session = ""
		case "session_died", "session_failed", "session_aborted":
			// The other failures leave the bead with its session.
			if t.session == session {
				t.session = ""
			}
		case "session_model_mismatch":
			models[session] = word("reported")
		case "claimed", "taken":
			if unborn[session] {
				break // nobody began: the bead goes on waiting
			}
			c := store.ETABuildClaim{Bead: b.ID, Group: group, Stage: stage, Session: session, At: e.At, Seq: e.Seq}
			if e.Kind == "taken" {
				c.Stage = t.stage
			} else {
				if stage != t.stage { // how it came here is not in the log
					t.stage, t.in = stage, false
				}
				t.visited = store.AppendVisited(t.visited, stage)
				g, known := y.groups[group]
				in(stage).shelf = in(stage).shelf || y.shelf(b, stage, g)
				// The yard hands people their work as it arrives, so theirs is
				// taken only when one of them says so. Without its group the
				// claim gives no time worked, and hides an older taking.
				if word("kind") != "" { // an agent
					models[session] = word("model")
				} else if !known || g.Runner == "herdr" {
					// People or a script, of a group that is gone or works
					// with agents by now: nothing says which it was.
					c.Group, t.in = "", false
				} else if g.Runner == "manual" {
					c.Group = ""
				}
			}
			claims = append(claims, c)
			if c.Group != "" {
				endWait()
				t.session = session
			}
		case "advanced":
			from, to := word("from"), word("to")
			if from == to {
				t.session = "" // the move ended the session, not the stay
				break
			}
			if t.wait > 0 { // of a bead nobody had taken, if it was ever ready
				endWait()
			}
			t.visited = store.AppendVisited(t.visited, from)
			if counts && store.IsSendBack(t.visited, from, to) {
				in(to).SentBack++
			}
			t.visited = store.AppendVisited(t.visited, to)
			exits = append(exits, store.ETABuildExit{Bead: b.ID, Group: group, Stage: from, At: e.At, Seq: e.Seq})
			enter(to)
		}
	}
	for i, p := range store.PairETABuilds(claims, exits, failed) {
		if x := exits[i]; p.Claim >= 0 && !x.At.Before(since) {
			in(x.Stage).works = append(in(x.Stage).works, x.At.Sub(claims[p.Claim].At))
		}
	}
	for _, c := range claims {
		model, agent := models[c.Session]
		if !agent {
			continue
		}
		u, ok := usage[c.Session]
		if !ok {
			u.missing = "none yet"
		}
		counts := !c.At.Before(since)
		use(c.Group, model, false).add(c.Bead, u, counts)
		if counts {
			in(c.Stage).Sessions++
			if _, ok := failed[c.Session]; ok {
				in(c.Stage).Failed++
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(uses)) {
		r, per := uses[key], []int{}
		if r.Sessions > 0 {
			rep.Usage = append(rep.Usage, r)
		}
		if !r.Crew {
			r.Beads = len(r.beads)
		}
		for id := range r.beads {
			if n := r.tokens[id]; n >= 0 && y.beads[id].Status == "closed" {
				per = append(per, n)
			}
		}
		if r.Counted = len(per); r.Counted > 0 {
			m := medianTokens(per)
			r.PerBead = &m
		}
	}
	rep.Waiting = y.waiting(trails)
	for _, w := range rep.Waiting {
		in(w.Stage).Waiting++
	}
	rep.Waiting = rep.Waiting[:min(len(rep.Waiting), 3)]
	longest := -1
	for _, s := range rep.Stages {
		s.Wait, s.Work, s.Beads = medianOf(s.waits), medianOf(s.works), len(s.beads)
		// Fewer than a handful of waits say nothing of a stage.
		if !s.shelf && s.Wait.Samples >= 5 && *s.Wait.Seconds > longest {
			rep.Slowest, longest = s.Stage, *s.Wait.Seconds
		}
	}
	rep.Stages = slices.DeleteFunc(rep.Stages, func(s *reportStage) bool {
		return s.Wait.Samples+s.Work.Samples+s.Waiting+s.Beads+s.SentBack+s.Sessions == 0
	})
	return rep
}

// weeks counts the closed beads by calendar week, from the first bead of a
// yard younger than the window. A train and a folded bead are left out: the
// wagons and the bead it went into are counted.
func (y reportYard) weeks(since, now time.Time) []reportWeek {
	first := now
	for _, b := range y.beads {
		if b.CreatedAt.Before(first) {
			first = b.CreatedAt
		}
	}
	since = slices.MaxFunc([]time.Time{since, first}, time.Time.Compare).In(now.Location())
	weeks := []reportWeek{}
	monday := time.Date(since.Year(), since.Month(), since.Day()-(int(since.Weekday())+6)%7, 0, 0, 0, 0, now.Location())
	for ; monday.Before(now); monday = monday.AddDate(0, 0, 7) {
		w := reportWeek{From: monday, To: monday.AddDate(0, 0, 7), Whole: true}
		if w.From.Before(since) {
			w.From, w.Whole = since, false
		}
		if w.To.After(now) {
			w.To, w.Whole = now, false
		}
		for id, b := range y.beads {
			reason, f := deref(b.CloseReason), y.flows[id]
			switch {
			case b.Status != "closed" || b.ClosedAt == nil || b.ClosedAt.Before(w.From) || !b.ClosedAt.Before(w.To),
				b.Type == store.TypeTrain, strings.HasPrefix(reason, "folded into "):
			// An end stage closes with its own name as the reason. Where no
			// flow says how work ends, its close does.
			case f == nil, len(f.Terminal) == 0, reason == b.Stage && reason == cmp.Or(web.LandingTerminal(f.Terminal), f.Terminal[0]):
				w.Finished++
			default:
				w.Unfinished++
			}
		}
		weeks = append(weeks, w)
	}
	return weeks
}

// waiting is the beads that wait to be taken, the longest wait first. Where
// the log lacks the start of a wait, it is as old as the stay in the stage.
func (y reportYard) waiting(trails map[string]*reportTrail) []reportWait {
	out := []reportWait{}
	for id, b := range y.beads {
		g, people := y.people[id]
		t := cmp.Or(trails[id], &reportTrail{})
		if b.Status == "closed" || b.Hold || len(b.WaitsOn) > 0 || people && y.shelf(b, b.Stage, g) ||
			b.Group != nil && (!people || t.session != "") { // an agent, a script or a person has it
			continue
		}
		since := y.stays[id].StayStart
		if t.ready() && t.stage == b.Stage {
			since = t.last.Add(-t.wait)
		}
		out = append(out, reportWait{id, store.OneLine(b.Title), b.Stage, since})
	}
	slices.SortFunc(out, func(a, b reportWait) int { return cmp.Or(a.Since.Compare(b.Since), strings.Compare(a.ID, b.ID)) })
	return out
}

// collectYardReport reads the log and the yard through st. It writes nothing.
func collectYardReport(ctx context.Context, st store.API, since time.Time, depot string) (*yardReport, error) {
	if depot != "" {
		if _, err := st.GetDepot(ctx, depot); err != nil {
			return nil, err
		}
	}
	var evs []store.Event
	for after := uint64(0); ; after = evs[len(evs)-1].Seq {
		page, err := st.EventsSince(ctx, after, 1000)
		if err != nil {
			return nil, err
		}
		if evs = append(evs, page...); len(page) < 1000 {
			break
		}
	}
	// An event keeps the name its group had. Read it as the one it has today.
	today := map[string]string{}
	for _, e := range slices.Backward(evs) {
		if from, _ := e.Data["from"].(string); e.Kind == "group_renamed" {
			to, _ := e.Data["to"].(string)
			today[from] = cmp.Or(today[to], to)
		} else if group, _ := e.Data["group"].(string); today[group] != "" {
			e.Data["group"] = today[group]
		}
	}
	beads, err := st.ListBeads(ctx, store.BeadFilter{All: true, Depot: depot})
	groups, err1 := st.Groups(ctx)
	routes, err2 := st.Routes(ctx)
	seats, err3 := store.ReadSeating(ctx, st)
	settings, err4 := st.Settings(ctx)
	if err := errors.Join(err, err1, err2, err3, err4); err != nil {
		return nil, err
	}
	y := reportYard{depot: depot, beads: map[string]store.Bead{}, flows: map[string]*store.Flow{}, groups: map[string]store.Group{}, people: map[string]store.Group{}}
	for _, g := range groups {
		y.groups[g.Name] = g
	}
	// Beads of one depot, type and pin share a flow, so one of them is asked
	// for all. A flow that cannot be read counts as none.
	flows, open := map[string]*store.Flow{}, []string{}
	for _, b := range beads {
		if b.Type == store.TypeQuestion {
			continue // it only carries a question: nobody works it
		}
		key := deref(b.Depot) + "\x00" + b.Type + "\x00" + store.PinnedFlow(&b)
		if _, asked := flows[key]; !asked {
			flows[key] = nil
			if next, err := st.NextStages(ctx, b.ID); err == nil {
				flows[key] = next.Flow
			}
		}
		y.beads[b.ID] = b
		if f := flows[key]; f != nil {
			y.flows[b.ID] = f
		}
		if b.Status != "closed" {
			open = append(open, b.ID)
			if g, ok := store.ManualGroup(seats, routes, b, settings[store.OperatorSetting], y.groups); ok {
				y.people[b.ID] = g
			}
		}
	}
	if y.stays, err = st.BeadStays(ctx, open); err != nil {
		return nil, err
	}
	return summarizeYard(evs, y, since, time.Now()), nil
}

// printYardReport prints the report for a terminal of 100 columns.
func printYardReport(w io.Writer, rep *yardReport) {
	day := func(t time.Time) string { return t.Local().Format("2 Jan 2006") }
	fmt.Fprintf(w, "From %s to %s.\nTimes and tokens per bead are medians over as many as the brackets say; - is unknown.\n", day(rep.Since), day(rep.Until))
	if rep.LogFrom != nil && rep.LogFrom.After(rep.Since) {
		fmt.Fprintf(w, "The event log starts on %s: all but the finished work is counted from then.\n", day(*rep.LogFrom))
	}
	tw := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	defer tw.Flush()
	section := func(title, header string, rows int) {
		tw.Flush()
		if rows == 0 {
			header = "nothing"
		}
		fmt.Fprintf(tw, "\n%s\n%s\n", title, header)
	}
	// The middle goes, since names that share a start differ at the end.
	cut := func(s string, n int) string {
		if r := []rune(s); len(r) > n {
			return string(r[:n/2]) + "…" + string(r[len(r)-(n-1)/2:])
		}
		return s
	}
	section("HOW MUCH GETS DONE", "WEEK FROM\tFINISHED\tCLOSED UNFINISHED", len(rep.Weeks))
	for _, k := range rep.Weeks {
		note := ""
		if !k.Whole {
			note = ", part of a week"
		}
		fmt.Fprintf(tw, "%s%s\t%d\t%d\n", k.From.Local().Format("2 Jan"), note, k.Finished, k.Unfinished)
	}
	section("HOW LONG EACH STAGE TAKES, AND HOW GOOD IT IS", "STAGE\tWAIT\tWORK\tWAITING NOW\tBEADS\tSENT BACK\tFAILED", len(rep.Stages))
	for _, s := range rep.Stages {
		failed := "-"
		if s.Sessions > 0 {
			failed = fmt.Sprintf("%d of %d", s.Failed, s.Sessions)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%d\t%d\t%d\t%s\n", cut(s.Stage, 22), s.Wait, s.Work, s.Waiting, s.Beads, s.SentBack, failed)
	}
	section("WHAT IT USES", "GROUP\tMODEL\tBEADS\tTOKENS/BEAD\tTOKENS\tSESSIONS\tNOT COUNTED", len(rep.Usage))
	for _, u := range rep.Usage {
		group, beads, per, total := cut(u.Group, 22), fmt.Sprint(u.Beads), "-", "-"
		if u.Crew {
			group, beads = cut(u.Group, 15)+" (crew)", "-"
		}
		if u.PerBead != nil {
			per = fmt.Sprintf("%s (%d)", shortTokens(*u.PerBead), u.Counted)
		}
		if u.Tokens != nil {
			total = lowerBound(shortTokens(*u.Tokens), u.Partial, u.Uncounted, 0)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%d\t%d\n", group, cut(cmp.Or(u.Model, "-"), 22), beads, per, total, u.Sessions, u.Uncounted)
	}
	if rep.Depot == "" {
		fmt.Fprintln(tw, "A crew session that still runs is not in it yet.")
	}
	section("WHERE IT IS STUCK", "BEAD\tSTAGE\tWAITS FOR\tTITLE", len(rep.Waiting))
	for _, p := range rep.Waiting {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.ID, cut(p.Stage, 20), limits.Span(rep.Until.Sub(p.Since)), cut(p.Title, 40))
	}
	if rep.Slowest != "" {
		fmt.Fprintf(tw, "Of the work that was taken or moved on, the longest median wait was at %s.\n", rep.Slowest)
	}
}

func (a *app) reportCmd() *cobra.Command {
	var since, depot string
	cmd := &cobra.Command{
		Use:   "report",
		Short: "How the yard performs: work done, time, quality, tokens, what is stuck",
		Long: `Say how the yard performs. Journals, memories, kept pages and questions are no
work and are not counted.

FINISHED beads reached the end their flow lands on (merged, done or live, else
the first end it names), or closed where no flow governs them. CLOSED
UNFINISHED is the rest: dropped at another end, or closed by hand. A bead
folded into another and a train are in neither, since that other bead and the
train's wagons are counted.

Stages of one name count together whatever their flow; --depot keeps depots
apart. WAIT is from ready until someone takes the bead or moves it on, without
time held or blocked, and starts anew when a session gives the bead back. WORK
is from taken to leaving the stage. People take work when one of them says so,
not when the yard hands it to them. BEADS came to the stage, SENT BACK is how
often from a later one, a question's answer too. FAILED is agents' sessions
that failed, died or got stuck.

TOKENS are new tokens: fresh input, cache writes and output. TOKENS/BEAD is
over closed beads with every session counted in full. Sessions NOT COUNTED
left no count or have none yet, and make TOKENS a lower bound (≥).

What waits by intent is not called stuck: a queue, a siding, work with someone
outside, and the first stage of a flow where people work it. Where the log
lacks the start of a wait, WAITS FOR is the time spent in the stage.`,
		Args: cobra.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			from, err := parseSince(since)
			if err != nil {
				return fmt.Errorf("--since: %w", err)
			}
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			rep, err := collectYardReport(c.Context(), st, from, depot)
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), rep, func(w io.Writer) { printYardReport(w, rep) })
		},
	}
	cmd.Flags().StringVar(&since, "since", "30d", "how far back: 7d, 12h, 30m or RFC3339")
	cmd.Flags().StringVar(&depot, "depot", "", "only this depot's work, without the crew, which belongs to no depot")
	return cmd
}
