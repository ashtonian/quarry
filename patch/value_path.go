package patch

import (
	"github.com/ashtonian/quarry/core"
)

// valuePath is where a member stands below a value: the path to what holds
// it, then its token, a member's name or an element's index. nil is the
// value itself. The members of one object or list share the path to it, so a
// walk takes one step a member however long the names above it are, and a
// path is written as text for the findings reported alone.
type valuePath struct {
	above *valuePath
	token string
	// rest, where it is set, continues the path from above in the token's
	// place: a path found below a value, placed where that value stands.
	rest *valuePath
}

// pathOf is the path of tokens.
func pathOf(tokens ...string) *valuePath {
	var path *valuePath
	for _, token := range tokens {
		path = path.member(token)
	}
	return path
}

// pointerPath is the path a JSON Pointer names, which the package wrote.
func pointerPath(pointer string) *valuePath {
	tokens, err := core.ParsePointer(pointer)
	if err != nil {
		path := pathOf(pointer)
		return path
	}
	path := pathOf(tokens...)
	return path
}

// member is the path of the member token names of what stands at p.
func (p *valuePath) member(token string) *valuePath {
	path := &valuePath{above: p, token: token}
	return path
}

// join is rest, a path below the value at p, as a path of p's own.
func (p *valuePath) join(rest *valuePath) *valuePath {
	switch {
	case p == nil:
		return rest
	case rest == nil:
		return p
	}
	path := &valuePath{above: p, rest: rest}
	return path
}

// tokens are p's tokens, outermost first.
func (p *valuePath) tokens() []string {
	tokens := p.appendTo(nil)
	return tokens
}

func (p *valuePath) appendTo(tokens []string) []string {
	if p == nil {
		return tokens
	}
	tokens = p.above.appendTo(tokens)
	if p.rest != nil {
		tokens = p.rest.appendTo(tokens)
		return tokens
	}
	tokens = append(tokens, p.token)
	return tokens
}

// pointer is p as a JSON Pointer, empty for the value itself.
func (p *valuePath) pointer() string {
	pointer := core.FormatPointer(p.tokens()...)
	return pointer
}

// memberSet is a set of members of one value. It covers a member it holds and
// every member below one. Each path is followed once from each place, so
// what members cost is their number and not the length of their paths.
type memberSet struct {
	root memberPlace
	// added and asked are the paths followed to add a member and to ask for
	// one: a member added after another may hold the places that one made.
	added, asked map[placeStep]*memberPlace
}

// memberPlace is a place some member of a memberSet stands at or below.
type memberPlace struct {
	held    bool
	members map[string]*memberPlace
}

// placeStep is path followed from a place.
type placeStep struct {
	from *memberPlace
	path *valuePath
}

func newMemberSet() *memberSet {
	set := &memberSet{added: map[placeStep]*memberPlace{}, asked: map[placeStep]*memberPlace{}}
	return set
}

// add puts the member at path in s, before s is asked what it covers.
func (s *memberSet) add(path *valuePath) {
	place := s.follow(&s.root, path, true)
	place.held = true
}

// covers reports whether s holds the member at path or one it is within.
func (s *memberSet) covers(path *valuePath) bool {
	place := s.follow(&s.root, path, false)
	covered := place != nil && place.held
	return covered
}

// follow is the place path leads to from a place. Adding makes the places it
// lacks; asking stops at the first held, which covers what is below it, and
// is nil where s holds nothing there.
func (s *memberSet) follow(from *memberPlace, path *valuePath, adding bool) *memberPlace {
	if from == nil || path == nil || from.held && !adding {
		return from
	}
	followed := s.asked
	if adding {
		followed = s.added
	}
	step := placeStep{from: from, path: path}
	place, known := followed[step]
	if known {
		return place
	}
	place = s.follow(from, path.above, adding)
	if path.rest != nil {
		place = s.follow(place, path.rest, adding)
	} else {
		place = place.to(path.token, adding)
	}
	followed[step] = place
	return place
}

// to is the place of the member token names at p, as memberSet.follow reads
// it.
func (p *memberPlace) to(token string, adding bool) *memberPlace {
	if p == nil || p.held && !adding {
		return p
	}
	place := p.members[token]
	if place != nil || !adding {
		return place
	}
	place = &memberPlace{}
	if p.members == nil {
		p.members = map[string]*memberPlace{}
	}
	p.members[token] = place
	return place
}
