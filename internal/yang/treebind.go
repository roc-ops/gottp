package yang

// ResolveBindings resolves template yang= paths in the module set srcs
// make, as the template's check does (BuildModuleSet, then
// FindSchemaByPath on each path as written), for the YANG viewer's
// template links (#870). It returns, for each path that names a data
// node, that node's binding as a tree node gives it ("<module>:<node>/...",
// TreeNode.Binding), and for each other path why not. A path gottp
// refuses (an ambiguous prefix, several modules, not found, a choice or
// case, an rpc's or notification's node) binds nothing, so a viewer
// never links it. err is set when the module set doesn't load.
func ResolveBindings(srcs []Source, paths []string) (bindings, errs map[string]string, err error) {
	ms, err := BuildModuleSet(srcs, nil)
	if err != nil {
		return nil, nil, err
	}
	bindings = map[string]string{}
	errs = map[string]string{}
	for _, p := range paths {
		e, err := ms.FindSchemaByPath(p)
		switch {
		case err != nil:
			errs[p] = err.Error()
		case e == nil:
			errs[p] = "no node"
		default:
			if b := bindingOf(e); b != "" {
				bindings[p] = b
			} else {
				errs[p] = "not a data node a group can bind"
			}
		}
	}
	return bindings, errs, nil
}
