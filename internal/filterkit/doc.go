// Package filterkit holds what the two backends of the filter grammar share
// and the grammar itself does not use: the refusals of a filter no statement
// renders and no plan evaluates, the reading of a list operand and a text
// operand, and a point's members, a bounding box and a polygon as
// internal/geo reads them. It names the grammar's types, so it sits above
// package filter, where internal/filterbase and internal/jsondoc sit below
// it.
package filterkit
