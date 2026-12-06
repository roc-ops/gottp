package yang

import "fmt"

// Source is one module or submodule text for BuildModuleSet.
type Source struct {
	// Name is the name the text is added under (AddModule).
	Name string
	// Content is the module's text.
	Content string
	// Origin says where the text came from, for the error when it doesn't
	// add: "" for none, else such as "file 'x.yang'".
	Origin string
	// Err, when set, is an error the caller met getting this source (a
	// read failure): it is reported in its place and nothing is added.
	Err error
}

// BuildModuleSet builds the schema context of gottp's YANG validation from
// srcs, in their order, and features (ModuleSet.SetFeatures: nil leaves
// if-feature unevaluated, any non-nil list evaluates it). Every source is
// added before any is processed, so a module's imports resolve whatever
// the order. When any source fails to add, the error lists them all, and
// nothing is processed.
//
// It is the one way gottp builds a schema context: ParseWithValidation (so
// gate 2) and the public yang package both use it.
func BuildModuleSet(srcs []Source, features []string) (*ModuleSet, error) {
	ms, _, err := BuildModuleSetFeatures(srcs, features)
	return ms, err
}

// BuildModuleSetFeatures is BuildModuleSet, also returning the names in
// features that no module of the set defines (ModuleSet.SetFeatures).
func BuildModuleSetFeatures(srcs []Source, features []string) (*ModuleSet, []string, error) {
	ms := NewModuleSet()
	var errs []error
	for _, s := range srcs {
		if s.Err != nil {
			errs = append(errs, s.Err)
			continue
		}
		if err := ms.AddModule(s.Name, s.Content); err != nil {
			if s.Origin == "" {
				errs = append(errs, fmt.Errorf("failed to add module '%s': %w", s.Name, err))
			} else {
				errs = append(errs, fmt.Errorf("failed to add module '%s' from %s: %w", s.Name, s.Origin, err))
			}
		}
	}
	if len(errs) > 0 {
		return nil, nil, fmt.Errorf("failed to parse some YANG modules: %v", errs)
	}
	if err := ms.ProcessAllModules(); err != nil {
		return nil, nil, err
	}
	// A name no module defines is a warning in each validation's results.
	unknown := ms.SetFeatures(features)
	return ms, unknown, nil
}
