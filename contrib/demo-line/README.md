# contrib/demo-line

The files of a demo for yardr: a small project to work in, and four pieces of
work to put through a yard's flow, each short enough to watch from the moment
it starts to its landing. The design is
`docs/design/2026-12-15-yardr-ymgc-demo-line.md`: it says what the demo shows,
to whom, and how it runs. This directory holds the project and the pieces of
work. Nothing in it touches a yard; it is files, and a test of them.

| Path | What it is |
|---|---|
| `seed/` | the project, `tally`: a Go command that counts the words of its input, with its tests and a `test` script |
| `beads/` | the four pieces of work, one Markdown file each |
| `demoline_test.go` | the test of the two above: the project passes its own test command, each bead file has the form below, and neither names anything of the yard that runs the demo |

## What stays local and what is public

The toy repository stays local. It is made from `seed/`, on the machine that
runs the demo, with no remote, and nothing in it is pushed anywhere.

The demo's beads are another matter. Their titles, bodies and moves are public
on signalbox, yardr's public view of a yard. Whether it shows notes and a
reviewer's words depends on how it is run, so they are written as public too. A
demo bead therefore names nothing of the yard that runs it: no person, depot,
bead or memory of that yard, and no customer. The test here holds `beads/` and
`seed/` to that.

## The project

`seed/` is `tally` as the demo starts it. Its test command is `./test`: it
fails when `gofmt -l` lists a file or when `go test ./...` fails, and it needs
Go and nothing else (the project has no dependency, so it needs no network). It
takes a second or two once Go has built the standard library on the machine,
and longer on a machine whose build cache is empty, which compiles it first.
Where it finds no `go` or `gofmt` on `PATH` it exits 2 and says so: 2 is how a
test command says it could not run at all, and the landing holds the work for
it instead of sending it back as it does for the 1 of a failing test. An
isolated yard is one such place unless Go is installed in a system directory,
since its `PATH` is only its own `bin` and the system's. To run it by hand in a
copy:

```sh
dir=$(mktemp -d)
cp -R contrib/demo-line/seed/. "$dir"
"$dir"/test
```

The project is laid out in steps that each have a place: `main.go` reads the
arguments and prints, `input.go` says where the input comes from, and
`count.go` says what is counted. Its README is divided along the same lines.
The four beads are each about one step, so that their changes touch different
files or lines and can land in any order without a rebase conflict.

`./test` does not read the project's README. A rule that a new flag is named
there is for whoever reviews, not for the test command (see bead 3).

## The beads

A file holds one bead: its title on the first line, a blank line, then its body
in Markdown. That is the form `yardr bead create - -b -` reads from standard
input. Each says what to change and how to see it work, in a few lines that a
small model finishes in two or three minutes:

1. `1-lines.md`: count lines with `-l`. Its body asks for the flag to be named
   in the README.
2. `2-files.md`: read the files named as arguments, not only standard input.
3. `3-top.md`: print the N most common words with `--top N`. Its body does not
   ask for the flag to be named in the README. A reviewer whose rule is that a
   new flag is named there sends the first attempt back for it.
4. `4-no-input.md`: say `no input` and exit with status 1 on an empty input.
