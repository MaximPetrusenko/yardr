package compute

import (
	"fmt"
	"strings"
	"time"
)

const InvalidCount = "compute: invalid tickets file, using auto"

func (c Count) reason() string {
	if c.Pressure >= 50 {
		return fmt.Sprintf("pressure %d%%", c.Pressure)
	}
	return fmt.Sprintf("load %d%%", c.Load)
}

func (c Count) String() string {
	if c.Off {
		return "tickets: off"
	}
	source := "set"
	if c.Auto {
		source = fmt.Sprintf("default, a third of %d cores", c.Cores)
	}
	return fmt.Sprintf("tickets: %d (%s), %d in effect (%s)", c.Tickets, source, c.Effective, c.reason())
}

func (c Count) inEffect() string {
	if c.Off {
		return "tickets off"
	}
	return fmt.Sprintf("%d of %d tickets in effect (%s)", c.Effective, c.Tickets, c.reason())
}

func (s Status) String() string {
	return fmt.Sprintf("%s, %d held, %d waiting", s.inEffect(), s.Held, s.Waiting)
}

func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

func (t Ticket) label() string {
	if t.Bead == "" {
		return fmt.Sprintf("pid %d", t.PID)
	}
	return oneLine(t.Bead)
}

func (t Ticket) minutes(at int64) int64 {
	return max(0, at-max(t.Asked, t.Granted)) / int64(time.Minute)
}

func (l List) waitLine(place int) string {
	var held []string
	for _, t := range l.Held {
		held = append(held, fmt.Sprintf("%s, weight %d, %s, %d m", t.label(), t.Weight, t.Command, t.minutes(l.At)))
	}
	line := fmt.Sprintf("compute: %s in line. %s.", ordinal(place), l.inEffect())
	if len(held) > 0 {
		line += " Held: " + strings.Join(held, ". ") + "."
	}
	return line
}

func (l List) String() string {
	var b strings.Builder
	b.WriteString(l.Count.String())
	row := func(place string, t Ticket) {
		urgency := "-"
		if t.Urgent {
			urgency = "P0"
		}
		fmt.Fprintf(&b, "\n%-6s %-12s %s  %-7s weight %d  %d m  %s", place, t.label(), urgency, t.Class, t.Weight, t.minutes(l.At), t.Command)
	}
	for _, t := range l.Held {
		row("held", t)
	}
	for i, t := range l.Waiting {
		row(ordinal(i+1), t)
	}
	return b.String()
}
