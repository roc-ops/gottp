package macro

// ExecPythonVars runs body, a python <vars> body, as Python TTP's
// load_python_exec does (exec of the text), as a Starlark macro block, and
// returns the variables its top-level code sets, as Go values. gottp
// reads a <vars> body as name = value lines; a named tag whose body has
// other lines is run with this too, to check that the lines gottp reads
// give what running it gives (#413).
func ExecPythonVars(body string) (map[string]interface{}, error) {
	e := NewStarlarkEngine()
	globals, err := LoadStarlarkSource(body, e.predeclared)
	if err != nil {
		return nil, err
	}
	out := make(map[string]interface{}, len(globals))
	for k, v := range globals {
		g, err := e.StarlarkToGo(v)
		if err != nil {
			return nil, err
		}
		out[k] = g
	}
	return out, nil
}
