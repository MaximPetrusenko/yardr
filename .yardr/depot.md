The depot's test command is `sh .yardr/test`, run in the worktree after the
last commit. It runs gofmt, shellcheck, go vet, go build, staticcheck, then
go test on the packages changed since the base (`YARDR_BASE`, which your
session has; its first line says what it compared with), every package that
imports one, and the packages its table says read a changed file by path.
The checks before the tests cover the whole tree, whatever you changed;
shellcheck's files are `.yardr/test`, `install.sh` and every `contrib` and
`conformance` script with a shell shebang, as CI's scan job has them, and a
machine without it fails the run with the line that says how to install it.
staticcheck is CI's pinned version, run with `go run` (the first run fetches
it into the module cache), and any finding fails the run. A one-off Go tool
runs pinned the same way, as `go run <tool>@<version>`, say
`go run golang.org/x/tools/cmd/goimports@v0.51.0`: an unpinned `go run` of it
demands a go.mod edit and is refused. The command runs the tests
without -race, whatever you changed: the race
detector runs at landing only (docs/testing.md R4), and the first line says
so. Run the gate directly. After selection it runs gofmt and shellcheck,
which compile nothing, so a finding of theirs fails the run before it asks
for a ticket. Then it asks `yardr compute` for one ticket covering the
other checks, tests and retries. A race run or a plain run covering at
least 70% of the packages asks for weight 2. Every other run asks for
weight 1, even when no tests are selected. A landing asks in class
`landing`, including a landing that changes nothing compiled.
A nested gate shares the caller's ticket. Use `yardr compute list` to see
who holds tickets and who waits. A plan and `sizes` take none. Where
`yardr compute` is unavailable, the gate says so and runs without a ticket.
The landing run (`YARDR_LANDING=1 sh .yardr/test` on a code change: the
selection plus the black-box suites, all under -race, vet for linux too,
and the store, dispatch, bdp and web suites again through the unix-socket client
when the selection holds one of them) is the assembly's: it runs once, on
exactly what lands, and a red one comes back to you. The whole suite (every
package) runs on a quiet machine, not at each landing. A landing that changes
nothing compiled (no .go file, no embedded file) is the plain run
there too; its first line says which it is, as it does for a landing
whose change cannot be selected (go.mod or go.sum, a deleted or moved file, a
file the table has no row for), which is still the whole suite. Run the landing run yourself only when the change is of a kind the plain
run cannot see: cross-package behaviour or tests in packages it skips, a data
race in concurrent code (the landing runs the detector under a weight-2
ticket), a test that reads a file by path
which the table in `.yardr/test` has no row for (add the row too), code a
test reaches by building the binary instead of importing it, or store,
dispatch, bdp or web behaviour over the socket. The assembly runs `.yardr/test`
as it is on main, so an edit to it on the branch is tested by your run
alone. The run ends with its test line, printed by the script itself: `test: sh
.yardr/test @ <commit>: pass, <n> packages ok, 0 failed, 112 s, waited 40 s
(base <base>, 7 files changed)` -- the result, the packages `ok` and `FAIL`,
the wall seconds, the seconds in the compute queue, the base the run
selected from and the number of files changed since it. A reviewer checks
the base and file count against the diff. A note carries it whole.

The baseline (builder step 2) is not `sh .yardr/test`: on an unchanged tree it selects nothing. Run `go test` on the packages the bead names, `go test ./internal/<pkg>/...` for each, before your first edit. Wait for it to end before you change a file, since go test compiles the sources as it reads them. If your tool's timeout is shorter than the run, run it in the background, but edit nothing until it has ended. Note what was red.

Once a test line on this branch is green, run each later commit of yours from it: `YARDR_BASE=<the commit that line names> sh .yardr/test`. Its selection is then what those commits changed, what imports it and what reads it, as docs/testing.md says for a stage that committed. Name both lines on your note. If you rebased since that line, run from the session's base instead.

Before it selects anything the run reads the free space of the volumes it
writes to (GOCACHE's, GOTMPDIR's, TMPDIR's), and under its floor on any of
them it prints one line, `test: cannot run: <n> GiB free on the volume of ...`,
and exits 2 with no test line (docs/testing.md, The disk floor). That is the
machine's disk and not your change: free nothing that is not yours, mail the
yardmaster, and hold the bead until there is room.

A burn inside a builder's or reviewer's session runs at `-x 1` and names one
suspect test (`contrib/burn/burn -x 1 PACKAGE TEST`, the proof docs/testing.md
R2 asks of a fix for a test that fails only under load), never at the default
factor of 5. A burn's loops are niced, so they yield the cpus, but they still
load the machine that every gate and landing runs on. Heavy commands queue for
compute tickets ([docs/compute.md](../docs/compute.md)). A burn at any higher
factor, the default included, runs outside a session, when the line is idle.

Anything that starts agents is tested in an isolated yard, never the
operator's herdr session or yard. From the worktree:
`contrib/isolated-yard/isolated-yard up` builds one in a directory D and
must print `command -v claude, in a pane: D/bin/claude` and an empty agent
list; if it does not, stop. Run every command of the test as
`D/e <command>` (`D/e yardr ...`, `D/e herdr ...`), never bare: `D/e` is
`env -i`, so your session's HERDR_SOCKET_PATH and YARDR_* cannot reach the
real herdr or yard. Agents are kind `claude` only: `D/bin/claude` is a
stand-in, and D/agents.log shows what each was started with. `D/e`
isolates environment and sockets, not TCP ports: a server a trial starts
takes a free loopback port (127.0.0.1:0), never a fixed one. 8791 is
yardr web's, and 8790 is the hook listener's suggested port. A listener
on 127.0.0.1 stands in front of the real one on all addresses. Afterwards
`contrib/isolated-yard/isolated-yard down D` stops everything by pid and
removes D. Never pkill -f.

Builders do not push: for a bead of this depot the brief never says you
may, and the assembly lands the branch from the worktree. Never run
`go install` or otherwise install yardr from a worktree: the running
server and daemon replace themselves with what is installed, so the
yardmaster installs after merge. Test with `go build -o` into a temp dir,
or `go test`.

A bead labelled `eyes` (its change shows: a page, a window, a view) reads the yardr design system first, before it draws anything: `readme.md` in the repository yardr-dev/yardr-design, cloned beside this one on this yard at /Users/mckean/projects/repos/yardr-design. Its tokens, type, marks and the railway vocabulary rule are the brand; copy tokens from `tokens/`, never invent colours or words. A shot of the web view is taken in an isolated yard, as `contrib/isolated-yard/README.md`, "Looking at a page of the view", says.

A change that moves or adds a package updates AGENTS.md in the same commit.
