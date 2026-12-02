module github.com/roc-ops/gottp/cmd/gottp

go 1.25.0

require github.com/roc-ops/gottp v0.0.0

require (
	github.com/dlclark/regexp2 v1.11.4 // indirect
	github.com/dop251/goja v0.0.0-20251103141225-af2ceb9156d7 // indirect
	github.com/go-sourcemap/sourcemap v2.1.3+incompatible // indirect
	github.com/google/go-cmp v0.7.0 // indirect
	github.com/google/pprof v0.0.0-20230207041349-798e818bf904 // indirect
	github.com/kr/text v0.2.0 // indirect
	github.com/openconfig/goyang v1.6.3 // indirect
	go.starlark.net v0.0.0-20251109183026-be02852a5e1f // indirect
	golang.org/x/sys v0.37.0 // indirect
	golang.org/x/text v0.30.0 // indirect
	gopkg.in/yaml.v3 v3.0.1 // indirect
)

// The command builds against the engine in this repository.
replace github.com/roc-ops/gottp => ../..
