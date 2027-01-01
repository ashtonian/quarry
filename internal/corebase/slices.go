package corebase

// Slices are n slices of width zero elements each, in one array. Each is
// capped at its own elements, so appending to one copies it rather than
// writing over the next.
func Slices[S ~[]E, E any](n, width int) []S {
	all := make([]S, n)
	elements := make(S, n*width)
	for i := range all {
		start, end := i*width, (i+1)*width
		all[i] = elements[start:end:end]
	}
	return all
}
