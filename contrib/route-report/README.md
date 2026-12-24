# contrib/route-report

One shell script that reads the event log and prints what each group's work
cost in each stage: time, rounds and tokens.

```sh
yardr events --since 30d --json | contrib/route-report/route-report
```

```text
events since 2026-10-01T09:00:00.123456Z
GROUP      STAGE   BEADS  SENT BACK  FAILED  MEDIAN  TOKENS/BEAD  TOKENS  UNCOUNTED  PENDING
builders   new     2      0.5        1       20m     4k           ≥5k     0          1
people     review  1      0          0       2h 3m   -            -       0          0
reviewers  review  1      0          0       5m      -            ≥0      1          0
```

It needs `jq` ([its install page](https://jqlang.org/download/)), runs no
yardr command itself and changes nothing. Give `yardr events` a `--since`:
without one it prints the newest 50 events only. The log goes back as far as
`YARDR_EVENT_RETENTION` keeps it, 90 days unless it is set.

A row counts the closed beads the group claimed in the stage. A bead that two
groups worked in one stage counts for both; one that is still open counts
nowhere.

- **SENT BACK** is how often per bead a move sent one back to the stage: a move
  to a stage the bead had reached before the one it left. A bead took one round
  more than it was sent back.
- **FAILED** is the group's sessions that failed, died or got stuck, each
  counted once.
- **MEDIAN** is the time from the claim to the move out of the stage. A session
  that failed, and one whose bead another group or nobody held by the move, has
  no such time.
- **TOKENS** is the new tokens of the group's agent sessions: fresh input, cache
  writes and output, without cache reads. **TOKENS/BEAD** is the median of the
  same per bead, over the beads whose sessions were all counted.
- **UNCOUNTED** is the agent sessions whose count is missing, and **PENDING**
  those with no count yet. With either, or with a count that falls short, TOKENS
  takes `≥`. A session of a person or a script has no count due and is in
  neither.

A `-` is a cell with nothing to say. A bead whose first moves are older than
`--since` is counted from the first event in it, so a send-back to a stage it
was in only before then is not seen.

The script reads these events and keys, and no others: `claimed` (`group`,
`stage`, `session`, `kind`), `advanced` (`from`, `to`, `group`),
`session_usage` (`session`, `usage`), `closed`, `reopened`, and the `session`
of the events that say a session failed. For a question it does not answer (one
model, one depot, one kind of bead), filter the same JSON with `jq` first, by
whole beads, or change the script.

`go test ./contrib/route-report/` runs it on made-up logs, and once on the
events a real store wrote.
