package pgxconn

import (
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ashtonian/quarry/internal/sqlexec"
)

// answered is the order the results of steps are read in, by index: that of
// their statements, those of one statement together (sqlexec.Answer).
func answered(steps []sqlexec.Step) []int {
	order := make([]int, 0, len(steps))
	for i, step := range steps {
		switch {
		case step.Answer == nil:
			order = append(order, i)
		case answers(steps, i):
			order = append(order, answeredBy(steps, i)...)
		}
	}
	return order
}

// answers reports whether step i is the first of those its Answer answers, at
// which the statement is queued.
func answers(steps []sqlexec.Step, i int) bool {
	for _, step := range steps[:i] {
		if step.Answer == steps[i].Answer {
			return false
		}
	}
	return true
}

// answeredBy are the steps the Answer of step i, its first, answers.
func answeredBy(steps []sqlexec.Step, i int) []int {
	parts := make([]int, 0, len(steps[i].Answer.Columns))
	for j := i; j < len(steps); j++ {
		if steps[j].Answer == steps[i].Answer {
			parts = append(parts, j)
		}
	}
	return parts
}

// queueAnswer queues the statement that answers step i of steps and others of
// them, each one's rows read through a part of the result, in turn, as queue's
// callback reads a statement's own.
func (r *batchRead) queueAnswer(b *pgx.Batch, steps []sqlexec.Step, i int) {
	answer := steps[i].Answer
	parts := make([]reading, 0, len(answer.Columns))
	for _, j := range answeredBy(steps, i) {
		parts = append(parts, readingOf(j, steps[j]))
	}
	args := pgxArgs(answer.Args)
	b.Queue(answer.SQL, args...).Query(func(rs pgx.Rows) error {
		if r.unwinding {
			return errUnwinding
		}
		// The first column is the statement's own.
		from := 1
		for n, of := range parts {
			width := answer.Columns[n]
			err := r.read(of, &part{Rows: rs, from: from, width: width})
			if err != nil {
				rs.Close()
				return err
			}
			r.done++
			from += width
		}
		rs.Close()
		return nil
	})
}

// part are the rows of one step of an Answer, and their columns alone: those
// of width from the column at from, until the row between two steps'.
type part struct {
	pgx.Rows
	from, width int
	// ended is set once the part's last row is read.
	ended bool
	// dest are the destinations of a whole row, nil but for the part's: pgx
	// skips a nil one.
	dest []any
}

func (p *part) Next() bool {
	if p.ended {
		return false
	}
	more := p.Rows.Next() && p.Rows.RawValues()[0] == nil
	p.ended = !more
	return more
}

// Close reads what the part's reader left of it, so that the next part begins
// at its first row. The result is closed after its last part (queueAnswer).
func (p *part) Close() {
	for p.Next() {
		continue
	}
}

func (p *part) Scan(dest ...any) error {
	if len(dest) != p.width {
		err := p.Rows.Scan(dest...) // pgx refuses it
		return err
	}
	if p.dest == nil {
		whole := p.Rows.FieldDescriptions()
		p.dest = make([]any, len(whole))
	}
	copy(p.dest[p.from:], dest)
	err := p.Rows.Scan(p.dest...)
	return err
}

func (p *part) FieldDescriptions() []pgconn.FieldDescription {
	fields := p.Rows.FieldDescriptions()[p.from : p.from+p.width]
	return fields
}

func (p *part) RawValues() [][]byte {
	values := p.Rows.RawValues()[p.from : p.from+p.width]
	return values
}
