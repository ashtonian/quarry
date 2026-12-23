// Package filterbase holds what the filter grammar and its backends share
// that names no type of the grammar and that no caller of quarry reads:
//
//   - the LIKE pattern syntax, its check, its match and its translation to
//     GLOB;
//   - quarry's own state on a field schema and on a JSON path (Field, Path).
//     The grammar's structs embed it unexported (FieldState, PathState), so
//     it is no part of their API, and the module's packages read and set it
//     through OfField and OfPath;
//   - the column whose Go type writes its own text (WrittenText);
//   - the errors of a refusal that names a field, a lookup or a relation,
//     with the two sentinels the grammar exports as its own;
//   - the reading of a lookup's stored value, a path member's type, a
//     distance and a tenant value, and the names of a point's members.
package filterbase
