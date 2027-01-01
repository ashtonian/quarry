//go:build unit

package observe

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

// namedObserver writes each call to calls, and puts its name in the context a
// stage runs under.
type namedObserver struct {
	name  string
	calls *[]string
}

type nameKey struct{}

func (n namedObserver) StageStart(ctx context.Context, s Stage) context.Context {
	before, _ := ctx.Value(nameKey{}).(string)
	*n.calls = append(*n.calls, fmt.Sprintf("%s starts %s under %q", n.name, s.Name, before))
	under := context.WithValue(ctx, nameKey{}, before+n.name)
	return under
}

func (n namedObserver) StageEnd(ctx context.Context, s Stage, end StageEnd) {
	*n.calls = append(*n.calls, fmt.Sprintf("%s ends %s under %q: %d %v", n.name, s.Name, ctx.Value(nameKey{}), end.Rows, end.Err))
}

func TestMulti_TellsEachInOrder(t *testing.T) {
	var calls []string
	observers := []Observer{namedObserver{"a", &calls}, nil, namedObserver{"b", &calls}}
	all := Multi(observers...)
	observers[0] = nil
	stage := Stage{StageDescription: StageDescription{Name: StagePage}}
	ctx := all.StageStart(t.Context(), stage)
	all.StageEnd(ctx, stage, StageEnd{Rows: 2, Err: errors.New("refused")})
	assert.Equal(t, []string{
		`a starts page under ""`,
		`b starts page under "a"`,
		`a ends page under "ab": 2 refused`,
		`b ends page under "ab": 2 refused`,
	}, calls)
}

// forgetful is an observer that returns no context.
type forgetful struct{ namedObserver }

func (f forgetful) StageStart(context.Context, Stage) context.Context { return nil }

func TestMulti_NamesTheOneThatReturnsNoContext(t *testing.T) {
	var calls []string
	all := Multi(namedObserver{"a", &calls}, forgetful{}, namedObserver{"b", &calls})
	stage := Stage{StageDescription: StageDescription{Name: StagePage}}
	assert.PanicsWithValue(t, `observe: observe.forgetful.StageStart returned a nil context for stage "page": it returns ctx, or ctx with something added`,
		func() { all.StageStart(t.Context(), stage) })
	assert.Equal(t, []string{`a starts page under ""`}, calls, "the one after it is not told")
}

func TestMulti_OfNoneOrOne(t *testing.T) {
	assert.Nil(t, Multi())
	assert.Nil(t, Multi(nil, nil), "a provider reports nothing to a nil observer")
	one := namedObserver{name: "a"}
	assert.Equal(t, Observer(one), Multi(nil, one))
}

func TestStageEnd_Outcome(t *testing.T) {
	for _, tt := range []struct {
		err  error
		want Outcome
	}{
		{nil, OutcomeOK},
		{errors.New("refused"), OutcomeError},
		{fmt.Errorf("reading: %w", context.Canceled), OutcomeCanceled},
		{fmt.Errorf("reading: %w", context.DeadlineExceeded), OutcomeTimeout},
		{ErrStageNotRun, OutcomeNotRun},
		{ErrStagePanicked, OutcomePanicked},
	} {
		t.Run(string(tt.want), func(t *testing.T) {
			assert.Equal(t, tt.want, StageEnd{Err: tt.err}.Outcome())
		})
	}
}
