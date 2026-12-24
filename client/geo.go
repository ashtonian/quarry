package client

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
)

// Point is a WGS 84 coordinate.
type Point struct {
	Lat float64 `json:"lat"`
	Lon float64 `json:"lon"`
}

// Shape is a region: a Box or a Polygon.
type Shape struct {
	topLeft, bottomRight Point
	points               []Point
}

// Box is the region between a top-left and a bottom-right corner.
func Box(topLeft, bottomRight Point) Shape {
	box := Shape{topLeft: topLeft, bottomRight: bottomRight}
	return box
}

// Polygon is the region inside points, in order; the server takes 3 to 100.
func Polygon(points ...Point) Shape {
	// A copy, never nil: the shape does not share the caller's backing
	// array, and a polygon of no points still encodes as one.
	copied := append(make([]Point, 0, len(points)), points...)
	polygon := Shape{points: copied}
	return polygon
}

// MarshalJSON encodes the shape as the server reads it.
func (s Shape) MarshalJSON() ([]byte, error) {
	if s.points != nil {
		data, err := json.Marshal(struct {
			Points []Point `json:"points"`
		}{s.points})
		return data, err
	}
	data, err := json.Marshal(struct {
		TopLeft     Point `json:"top_left"`
		BottomRight Point `json:"bottom_right"`
	}{s.topLeft, s.bottomRight})
	return data, err
}

// Geo is T's geographic field.
type Geo[T any] struct{ name string }

// NewGeo returns T's geographic field named name.
func NewGeo[T any](name string) *Geo[T] {
	geo := &Geo[T]{name: name}
	return geo
}

// Name is the field's name in the grammar.
func (g *Geo[T]) Name() string { return g.name }

// Near matches rows within meters of p. A distance that is not a positive,
// finite length is ErrOperand: the grammar's distances are positive.
func (g *Geo[T]) Near(p Point, meters float64) Cond[T] {
	near := Cond[T](Near(g.name, p, meters))
	return near
}

// Near is the condition that the geo field named field is within meters
// of p, of no row type: what Geo.Near builds.
func Near(field string, p Point, meters float64) Filter {
	if !(meters > 0) || math.IsInf(meters, 1) {
		invalid := Filter{err: fmt.Errorf("%w: %s %s: distance %vm is not a positive length", ErrOperand, field, OpNear, meters)}
		return invalid
	}
	near := Compare(field, OpNear, struct {
		Point
		Distance string `json:"distance"`
	}{p, strconv.FormatFloat(meters, 'f', -1, 64) + "m"})
	return near
}

// Within matches rows inside s.
func (g *Geo[T]) Within(s Shape) Cond[T] {
	within := Cond[T](Compare(g.name, OpWithin, s))
	return within
}

// Intersects matches rows whose geometry intersects s.
func (g *Geo[T]) Intersects(s Shape) Cond[T] {
	intersects := Cond[T](Compare(g.name, OpIntersects, s))
	return intersects
}

// Null matches rows whose field is null.
func (g *Geo[T]) Null() Cond[T] {
	null := Cond[T](Compare(g.name, OpNull, true))
	return null
}

// NotNull matches rows whose field is not null.
func (g *Geo[T]) NotNull() Cond[T] {
	null := Cond[T](Compare(g.name, OpNotNull, true))
	return null
}
