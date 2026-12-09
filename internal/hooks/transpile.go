package hooks

// transpileError error kompilasi TypeScript dengan posisi di file .ts (baris & kolom mulai 1).
type transpileError struct {
	msg          string
	line, column int
}

func (e *transpileError) Error() string                { return e.msg }
func (e *transpileError) Position() (line, column int) { return e.line, e.column }
