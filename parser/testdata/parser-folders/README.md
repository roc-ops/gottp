# Standalone parser folders

Parser folders (`manifest.yaml`, `template.ttp`, `samples/`, …) for the
`parser` package's tests: a standalone parser folder is a valid format of
its own. They are not libraries: a library is arranged by command (ADR
0005) and puts each software version's parser folder together in memory.
They keep the `<platform>/<software_version>/<command_stem>` paths of the
parsers they were copied from, the ids those parsers have in the library
fixtures `testdata/multi-input-library`, `testdata/multi-input-routing` and
`editor/testdata/example-library`.
