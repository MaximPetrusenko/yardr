# AGENTS.md

yardr routes beads of work to whoever works them. One Go module
(`yardr.dev/yardr`), one binary, one store (bbolt) with one writer. Start
with `README.md` (concepts) and `.yardr/depot.md` (how this depot is
worked); user docs live in `docs/` and are not repeated here.

## Layout

- `main.go`, `main_test.go`, `yardtest_test.go`: entry (routes to
  `cli.Execute`) and the root black-box suites, over the built binary and
  the test gate itself.
- `install.sh`: the one way yardr is installed and the only definition of
  where it goes (`~/.local/bin`), from a release or with `--from-source`;
  POSIX sh, tested in `contrib/release`. A release carries it beside the
  archives, never inside them (footplate and the site's sync refuse an
  archive member they do not know), and names it in `checksums.txt` with
  the archives, so that the signature on the checksums covers it and the
  site's sync, which takes it only against that line, accepts it.
- `internal/`: all Go code, one package per area (below). Nothing outside
  `internal/` imports it except `main` and the tests.
- `docs/`: user and design docs, including `docs/api.md` (the socket API
  contract), `docs/testing.md` (the test rules), `docs/contracts/` (the
  core's norm pages: one per contract, `core.md` for the core, its import
  rules, its line ceilings and the names it may not name), `docs/design/`,
  `docs/flows.md`;
  `docs/docs.go` beside them embeds the top-level pages in the binary (`yardr docs`).
- `packs/`: lines and connectors shipped inside the binary, plus the standalone
  default frames (`packs/packs.go` embeds them, `packs/shared.json` shows a file
  several packs have in each);
  per-service and per-depot-kind directories. `pageframe` is a standalone
  frame, not a line or connector: the default page, deck and board frames, one HTML
  file each, with `testdata/` holding the fragments their tests dress. One is not embedded:
  `template`, the skeleton a new source connector is copied from.
- `harnesses/`: one `<kind>.yaml` per agent harness kind, embedded and read
  by `internal/agents`.
- `contrib/`: operator and developer tools, each with its own README
  (assembly, burn, byhand, demo-line, deploy, github-mint,
  isolated-yard, linux-test, peer, print, release, route-report, server-yard,
  shot, github-standin, linear-standin). `contrib/contrib.go` embeds the
  scripts of assembly and deploy that the packs bring too. google-mint is no longer
  here: each google connector under `packs/` that acts as a Google account
  carries it as its declarations' mint command.
  `contrib/print` prints a page to PDF through Chrome or macOS's WebKit
  and counts the pages; its WebKit engine is WebKit's print path, not
  Safari's Print menu.
  `contrib/isolated-yard/provider` answers the offline Copilot CLI in a
  throwaway yard. `contrib/isolated-yard/term` gives its herdr client a
  terminal with colours.
  `contrib/server-yard/managers` installs the stand-in service managers
  that the server-yard suite and the yard-shape matrix
  (`contrib/isolated-yard/matrix_test.go`, run by the quiet run alone) both
  run the server-yard script against.
- `conformance/bdp`: BDP's provider kit run at `yardr bdp serve`
  (`probe-core.sh`), as CI's conformance job runs it at the commit its README pins.
  `probe-core-test.sh` drives that script through the paths a healthy server never
  shows. CI runs it, and so does the gate for a change under `conformance/`, through
  the Go test beside it (`YARDR_CONFORMANCE`, which `.yardr/test` sets).
- `.yardr/`: the yard's own rules for this depot: `depot.md`, the `test`
  gate, `flows/`, `roles/`, `security_paths` (the paths a reviewer may not
  call `done-safe` for).
- `.github/workflows/`: CI (`ci.yml`) and release.

## Packages (`internal/`)

To find your way inside one, run `go doc -short ./internal/<pkg>` first:
it lists every exported name with its comment, faster than grepping.

- `agents`: what yardr knows of each harness kind (models, login recipes)
  and the fetch data `yardr doctor` reports; not herdr's agent state. It also
  holds the kinds herdr starts and their programs (`kinds.go`) and builds the
  `store.Catalogue` the store is opened with (`agents.Catalogue`).
- `bdp`: serves the yard over HTTP as the Bead Protocol's Core reads;
  `docs/bdp.md`, Conformance, says what yardr claims.
- `blobpart`: a file a device gives the yard in parts (`PutBlobPart`), each
  part one call that fits the 1 MiB bound on a device's call: the parts wait
  in one file per upload under `<home>/blobs/parts/` until the file is whole
  and its hash is the one named, then go to `store.PutBlob`.
- `cards`: a person's asks, parked beads and previews as one card model,
  with the actions the caller may take (`Cards`, `GetCard`, `ActCard`): a
  translation over the store's reads and guarded writes, which `rpc` serves
  on the socket and the listener; no store state of its own.
- `chat`: the `yardr chat` terminal UI (bubbletea); not the socket API it
  reads through.
- `cli`: cobra commands, one file per area, registered in `root.go`; no
  business logic, which lives in the package the command calls.
- `compute`: the per-user ticket queue, its count and log, and running a
  command under a ticket without a yard server.
- `config`: yard settings, the home layout, `YARDR_*` environment, and
  running operator-configured commands for what they print.
- `depotfile`: reads a depot's files at its base (the standing working-rules
  file, roles), and is the call `DepotFile` (`edit.go`): a flow or stage file
  read there, or saved as one commit on the base, pushed as a landing pushes.
- `dispatch`: the daemon's pass: wakes on a committed write, re-reads
  state, routes beads, runs the crew, keeps backups, keeps the disk while it
  is short (`diskkeep.Looks`), removes rotated
  GOCACHE directories when their grace ends (and inside it, while the disk
  is under the gate's floor and no go process can hold them), has a
  harness forget a session it started once its file's days have passed,
  sends the daily telemetry batch when the operator turned it on; never
  polls.
- `diskkeep`: keeping the machine's disk free for the builds of gates and
  landings (GOCACHE trimming and rotation, stale go-tmp), run by `yardr disk keep`
  and by the daemon while the disk is short (`Looks`); its removal
  of rotated caches past their grace is also the daemon's (`Sweep`), and so
  is that of the ones inside it that no go process can hold, while the
  disk is under the gate's floor (`FloorGB`, held to `floorgib` by a test).
- `edgelink`: the yard's side of the edge (`yardr edge connect`): fetching
  the edge's key and enrolling the yard by a code, each call signed with the
  yard's key (the member and preview reports and the read of where members
  stand among them), and the link `yardr server` keeps open to it (dialled,
  challenged, every frame checked, served with the listener's mux); the
  edge itself is the `yardr-hosted` router, not here.
- `eta`: arrival-time estimates and the arrivals board rows.
- `hooks`: receives webhooks (GitHub, Linear, …), routes envelopes into
  yard events; declared-source notifiers live here too.
- `jwtkeys`: a signed token checked against the keys a JWKS address serves:
  the set fetched, kept and replaced, and the signature, issuer, audience,
  expiry and not-before verified; a leaf, with no say in whom a token speaks
  for.
- `limits`: what a harness subscription still carries, answered by the
  operator's command through a yard source; no provider logic. Its
  Reader is the minute-coalesced snapshot: the daemon holds one, which
  the `Limits` call on the socket and the listener and `/limits` share.
- `mcp`: the yard as an MCP server for a person's own client: the tool
  contract (names, schemas, plain-words results) defined once, and the
  local stdio server (`yardr mcp`) as one adapter over it; the edge's
  remote endpoint is another adapter, not here. Beside the tools, the
  one-way Claude Code channel (`yardr mcp-channel`, `channel.go`) tells
  that person their mail, questions and finished work as they happen,
  in the same words (`push.go`), from a server of its own.
- `notify`: one message to a person through the source their record names;
  decides nothing about what is told.
- `otel`: trace context plus a hand-written OTLP/HTTP exporter; no SDK.
- `pack`: reading, checking, planning and applying import files.
- `pairing`: the pairing request paths under the peers' listener; a leaf.
- `peer`: who is on the other end of a unix socket (pid, process tree, the
  session it was started in), so the store recognises a call from a
  session's pane, a command left running in the background included.
- `pprof`: Go's `net/http/pprof` on a unix socket of its own for the
  server (`YARDR_PPROF`) and the daemon (`YARDR_DAEMON_PPROF`); a leaf.
- `presenter`: the edge's presenter header (`X-Edge-Presenter`), the
  address of the account that presents a request on the link, mapped to a
  yard user through `web_jwt_users`; one rule for a pairing's redemption
  (`rpc`) and a member's read of a kept page (`preview`).
- `preview`: the yard's preview supervisor (part of `yardr server`): starts
  approved previews, keeps them running under their caps, captures their
  logs and carries their traffic on its yard-side endpoint; serves the
  files of a bead's worktree as a watch, which runs nothing; hands a kept
  page's requests to the handler the server gives it (`internal/web`'s);
  reports each preview to the edge, which answers the host it is opened at.
- `previewtest`: the app a preview's tests run: the test binary started
  again by the supervisor as a listener that serves its directory and logs
  each request, in place of `python3 -m http.server`, which asks the
  resolver for its own name before it listens; a package whose tests start
  it calls `MaybeServe` first in its `TestMain`.
- `rpc`: the store API over a local unix socket (`POST /call/<Method>`);
  the client is generated from `store.API`.
- `runner`: starts work: manual, exec and peer sessions, and what the herdr
  runner shares with them (the brief, a session's environment, the commit
  hook). An exec group with `exit=outcome` has its script's exit kept for the
  daemon to read (`exec_exit.go`). The runner list is built in one place,
  `builtinRunners` in `internal/cli/runners.go`.
- `runner/herdr`: the herdr runner: herdr agents in worktrees at
  `<root>/<depot>/<bead>`. It imports `runner`, never the other way.
- `scripttest`: stand-in scripts for tests (one launcher, symlinks to it), and
  the git environment and seeded repositories the runners' tests share.
- `server`: the `yardr server` process: owns the store, serves the socket,
  re-execs itself on upgrade.
- `source`: declared sources: declarations, credentials, mints, calls, and
  `Screen`, a pattern screen of an answer's text for what is aimed at the
  agent that reads it (a paraphrase evades it, so it is no protection); the
  operator's provider logic lives in commands, not here. `known/` holds the
  sources yardr carries for `yardr source add <name>` (aiquokka's limits
  source: no connector, since a connector may not bring a `limits` key).
- `standin`: fake outside services (a message service, a chat bot API,
  Google as a Chat app meets it, a customer system) and the edge for tests
  and tryouts, written from the services' docs and the design, not recorded;
  GitHub's and Linear's fakes are `contrib/github-standin` and
  `contrib/linear-standin`.
- `store`: the bbolt store and `API`, the interface everything uses
  (`*Store` in the owning process, `rpc.Client` elsewhere); migrations are
  `migrate_NNN_*.go`;
  opened with a `Catalogue` of the harness kinds, which it reads them from and
  refuses to open without (`catalogue.go`);
  imports no internal package except internal/peer and internal/source
  (arch_test rule (a)).
- `storetest`: throwaway stores for tests; with `YARDR_TEST_RPC=1` they
  talk over a real unix socket.
- `testload`: the factor of a test run, the larger of the one the gate gives
  a loaded race leg (`YARDR_TEST_LOAD`) and the machine's own load as a wait
  is armed; `Scale` makes a wait written for an idle box that many times
  longer, and `Loaded` says the factor is above 1; the contrib suites'
  fuses go through `Scale`; `PreferRealGit` puts git itself ahead of
  macOS's shim on PATH, for a suite whose tests make many git calls;
  `Running` and `GroupRunning` say whether a process, or a group, is still
  running, a zombie counting as dead, for a test that waits for what it
  killed (kill -0 answers for a zombie, and a container whose PID 1 does not
  reap leaves every orphan it killed one).
- `telemetry`: the opt-in telemetry switch, install id, day builder and
  the one POST of a batch to the compiled endpoint, behind `yardr
  telemetry on|off|show` and the daemon's telemetry pass; when to send,
  and the day's attempt, are `dispatch`'s.
- `version`: build identity, noticing when the binary was replaced, and
  keeping the daemon's own descriptors out of what it execs (self-replace,
  an exec group's command, the quiet run).
- `web`: the browser UI: server-rendered pages plus htmx; routes in
  `server.go`, CSS/JS in `assets/`.
- `webfinger`: looks a yard up by its address (`yardr peer link`, and the ask
  another yard sends): one bounded GET of its WebFinger record, dialled at a
  public address only, read into a `store.Invite`; adds no peer and keeps
  nothing.
- `yardkey`: making the yard's keypair and the request, link and frame
  signatures over the store's key types; no HTTP servers.
- `yards`: talking to peer yards (caller and receiver sides).

## Where to start

- New command: a method on `*app` in `internal/cli/<area>.go` returning a
  `*cobra.Command`, registered in `root.go`'s `AddCommand`; interactive
  forms use `huh` (see `groupform.go`), output goes through `a.out` so
  `--json` holds. A group (subcommands, no Run) gets its refusal of an
  unknown subcommand from `rootCmd` (`refuseStray`): give it no `Args`.
- New socket call: a method on `store.API` in `internal/store/api.go`,
  implemented on `*Store`; `go generate ./internal/rpc` rewrites the
  client, and the server exposes it as `POST /call/<Method>` by
  reflection (`internal/rpc/server.go`). If programs outside yardr may
  rely on it, add it to `Calls` in `internal/rpc/api.go` and to
  `apiCalls` in `internal/rpc/api_test.go`; the test writes its place in
  `docs/api.md` when run as
  `YARDR_UPDATE_GOLDEN=1 go test ./internal/rpc -run TestAPIDoc`.
  `internal/rpc/callcounts_test.go` writes down how many calls `Calls`,
  `OperatorCalls` and `listenerOnly` hold: raise the count of each you added
  to. A call in `OperatorCalls` is also named in `wantOperators`
  (`internal/rpc/user_test.go`).
  A field the doc promises, optional ones too, must be in at least one answer
  of the test yard (TestAPIContract, checkFields in internal/rpc/api_test.go):
  give the yard runAPI builds something that fills it. Check with
  `go test ./internal/rpc -run 'TestAPIDoc|TestAPIContract|TestCallsAreTheDocs|TestUserServesTheCallsAndNoOther'`.
- New web page: a handler in `internal/web/<area>.go` plus a route in
  `server.go`'s `routes()`; static files live in `internal/web/assets/`.
- New TUI: the bubbletea model in `internal/chat/`; the command that opens
  it is in `internal/cli/chat.go`.
- New line, connector or standalone frame: a directory under `packs/` plus its name in the `//go:embed`
  line in `packs/packs.go`.
- New harness kind: `harnesses/<kind>.yaml`; `agents.Harness` in
  `internal/agents` says what each field means.
- New store migration: `internal/store/migrate_NNN_<name>.go`, following
  the previous one.
- New permission gate in the store: an `Action` in
  `internal/store/policy.go` with its rule in `coreRules`, asked through
  `may` (`w.may`, `s.may`); a gate never compares the actor with a role
  or the operator setting itself, so a `Policy` set with `SetPolicy`
  decides every gate.
- Change to a file several packs have: `packs/shared.json` lists where each is
  held once and which packs show it, so one edit changes them all; read a pack
  through `packs.FS`, or `packs.Checkout` for its directory in a checkout, never
  through its directory's files.
- Change to merge-local: `contrib/assembly/merge-local` is the one the packs and
  `contrib/demo-line` use. Some of it is in other scripts too and changes there
  as well: the credit loop (from `credited=0`) in `integrate-train` and
  `pr-ci`, and each block under a `# --- <name>:` line in the scripts that line
  names (for `closefds`, those `closefdsScripts` lists, in
  `contrib/assembly/signal_test.go`). Check those with
  `go test ./contrib/assembly -run 'TestCopiedScriptBlocks|TestLowerRows|TestPRMergeSquash'`.

## Conventions

- Comments explain why, in full sentences, beside the code they justify,
  never as a retelling of the code or a history of it (what it used to do,
  which bead changed it); names match their neighbours. Prefer extending what
  is there over a new concept, flag or special case.
- Errors are lowercase prose built with `fmt.Errorf`, context outside and
  `%w` inside; expected cases are sentinels (`ErrNotFound`) that callers
  match with `errors.Is`.
- Files are lowercase, one area per file; tests live beside the code as
  `*_test.go`.
- A user doc, a line or connector's `SETUP.md`, a help text or a message the product
  prints is read on any yard, on Linux or macOS: it carries no path,
  version or fact of the machine it was written on (no `/Users/<name>`,
  no `/opt/homebrew`, no "this machine's", no version seen in a shell,
  no host name of its own: an example names a placeholder such as
  `yard.example.net`, and the root package's `TestNoFileNamesAMachineHost`
  holds every tracked file, tests too, to that);
  an install step names the tool's own install page and gives both
  platforms' commands where they differ, Homebrew as one way on macOS
  and never the only way; sample output uses `~` and the placeholder
  names the page declares; a bead id names a thing only in a design doc
  or an example that is plainly an example, never a promise of future
  work.
- Fixtures: throwaway stores from `internal/storetest`, stand-in scripts
  from `internal/scripttest`; wait on the effect, not on wall time. A
  package whose tests start a real yardr names its test binary to the
  servers it starts: its `TestMain` calls `storetest.NameTestBinary()`,
  which also gives the yardr it runs a long wait for a server to start
  (`YARDR_TEST_START_WAIT`).
- A wait in a contrib suite (a fuse against a hang, the deadline of a poll)
  is written for an idle box and goes through `testload.Scale`: the factor
  is the machine's load over its cores, 1 to 4, the larger of the one the
  gate gives the race leg (`YARDR_TEST_LOAD`) and the machine's own as the
  wait is armed, so no wait is raised by hand after it flakes in a landing.
  What a test measures, and what it gives the program under test as a
  deadline, does not go through it.
- A test package with 250 or more git calls invokes
  `testload.PreferRealGit()` in its `TestMain`, after it strips the `GIT_`
  variables from the environment; a smaller suite is left as it is. The
  count is a git first on PATH that appends a line to a file and execs the
  system's, over one `go test -count=1`: the tests', the code under test's
  and the scripts' calls alike. On macOS the git PATH finds is a shim that
  starts the real one, so each call is two execs, and a big suite makes
  thousands. It puts git's own directory first on PATH for the test process
  and what it starts, and leaves PATH as it is on any other system, or where
  a person's git is first already. It does not reach a git that runs under a
  PATH the suite builds itself (contrib/isolated-yard's `D/e`, an explicit
  `PATH=`).
- The test rules are `docs/testing.md` (per-package time budget, sleep
  budget, parallelism); the gate is `sh .yardr/test` in the worktree, and
  its printed `test:` line is the record of a run. A gate that finds a
  volume it writes to under its free-space floor (`floorgib`) prints one
  line and exits 2, with no test line: that is the machine's disk, not the
  change (docs/testing.md, The disk floor).
- A test in internal/cli or internal/web that cannot be `t.Parallel()`, because
  it sets PATH, the environment, a package's state or the working directory,
  needs a row in that package's `allowSerial` (parallel_test.go) naming the
  seam that keeps it serial. Check with
  `go test ./internal/cli -run TestOnlyAllowedTestsStaySerial`, which finds a
  missing row in under a second.
- A non-test Go file over 1000 lines has a ceiling that only falls (the
  `filesizes` table in `.yardr/test`), so a listed file cannot grow by a line
  and one with no row fails at 1000. A generated file, whose first line is the
  `// Code generated ... DO NOT EDIT.` marker (as `internal/rpc/client_gen.go`
  has), takes no row and no ceiling: it is exempt at any size, and the report
  names it so. Before planning a change to a Go file near or over 1000 lines,
  or one that adds lines to a package of the Line ceilings table
  (`docs/contracts/core.md`; a granted raise is a file of its own,
  `docs/contracts/raises/<bead id>.md`, never an edit of the table), run
  `sh .yardr/test sizes [path...]`: it reports
  each file's lines, ceiling and room in seconds, and after them the same for
  the package of each path under `internal/` that has a row in that table.
  A file names the package it is in. A directory names its own package and
  shows, of the files directly in it, the ones a run with no path would.
  With no path it reports the listed files, the files with little room left
  and every package of the table. It runs no gate step and exits 0. The gate
  fails a package over its ceiling in its "core package ceilings" step, after
  vet and before staticcheck and any go test. It also warns of every file
  with fewer than 50 lines of room under its ceiling, including listed files.
- The gate sets `GOFLAGS=-trimpath`, so one worktree's cached builds and
  test results serve the others. A source file's path in a trace or from
  `runtime.Caller` is then its import path: a test finds a repo file from
  its package directory (`../../packs/starter`) or through `packs.FS`.
- A `test: flaky:` line files itself: a failed package reruns once, and
  a pass on rerun appends one line to `yardr-flaky.log` in the git common
  dir, which the repo owns and every worktree shares: date, short sha,
  tests and packages, then `beads=<ids>` naming the change the run tested
  where it can say. A test the log already names files a backlog P3
  `Flaky: <Test> (<pkg>)`, or notes the open bead that already stands for
  it: its own, its top-level test's, or another subtest's of that test,
  matched by title and package. A test and its subtests fail together and
  share one bead, filed or noted once. Filing and noting are skipped where
  the yardr CLI is not there. A race fails the step without a retry, and
  a package that fails twice fails as before.
  A failure the disk caused is no flake: a failed test whose first-run block
  holds `no space left on device`, or a failed package with no named test
  whose output holds it, is named as the disk's in one line beside the rerun's
  result, with the df of the fullest of the volumes the run writes to, and is
  left out of the flaky line, the log and the filing, though the log already names
  it; a test that failed for another reason in the same run is a flake as
  before, and a rerun that hits the disk too fails the step with the disk's
  state.
  The rerun's output replaces the first run's, so the log line also keeps
  what the first run printed for each failed test, behind ` | `: its
  `--- FAIL:` line and the lines under it (6 lines of 200 bytes at
  most for a test, a longer line as its first 120 and last 77 bytes
  around `...`, each cut moved off the middle of a multibyte character,
  20 tests at most, a literal `\n` between lines); a
  failure with no `--- FAIL:` line keeps its timeout's panic line and
  running tests, its fatal error's or panic's line and the dump's head,
  else its first output lines, and a timeout names its running tests, a
  fatal error or panic its crashing test, in the head. The line ends with
  the load the gate measured as it wrote it (`load <avg> on <cores>
  cores`, or `load unknown`), so a flake on a quiet machine reads apart
  from one under load. The filed bead or the note carries the whole line.
  Only the part before the ` | ` names the tests that flaked and the beads
  the run was of. A hand reading old lines files or notes a repeat the
  same way, and files a failure that accuses the product (a race report,
  a product assertion, a wrong result rather than a timeout) as a bug, not
  a flake; otherwise the log line is the record, named in the handover
  note.
- Package line ceilings leave out generated non-test Go files as well; a
  file is generated where its first line matches
  `// Code generated .* DO NOT EDIT.`. The per-file and package counters
  apply that same rule.
- `gofmt`, `go vet`, `staticcheck` and `shellcheck` are clean on every
  change: shellcheck over `.yardr/test`, `install.sh` and every `contrib` and
  `conformance` script with a shell shebang, as CI's scan job has it, and the
  gate fails where it is not installed rather than skip it. staticcheck is
  the version CI's scan job pins, over every package: the version moves in
  `.github/workflows/ci.yml` and `.yardr/test` together (a test holds them to
  one command), and a deliberate exception is a `//lint:ignore` with its
  reason. The module builds with the Go in `go.mod`.

## What not to touch

- `internal/rpc/client_gen.go`: generated; change `internal/store/api.go`
  and run `go generate ./internal/rpc`.
- The sections of `docs/api.md`, `docs/pack-api.md` and `docs/groups.md`
  between `<!-- name: ... not by hand; YARDR_UPDATE_GOLDEN=1 ... -->` and
  `<!-- /name -->`: written by tests, so a hand edit fails them; change
  the generator and run the command the marker names. The generators are
  `apiCalls`, `apiOperatorCalls`, `apiEvents` and `apiErrors` in
  `internal/rpc/api_test.go`, the field lists in
  `internal/cli/packapi_test.go`, and `harnesses/<kind>.yaml`. A marker
  can stand thousands of lines above its text: search the page for
  `not by hand` before an edit.
- Git-ignored build outputs (`/yard`, `*.test`, `/dist`);
  there is no `vendor/` directory.
- `.yardr/depot.md` holds the yard's rules for builders. One of them: a
  change that moves or adds a package updates this map (AGENTS.md) in the
  same commit.
