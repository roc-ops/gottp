API Reference
=============

This page is a short tour of the public API of ``github.com/roc-ops/gottp``.
The full reference, with every type and doc comment, is on
`pkg.go.dev <https://pkg.go.dev/github.com/roc-ops/gottp>`_.

GoTTP has two APIs: a stateless one built around ``CompiledTemplate``, and a
stateful one that mirrors Python TTP's ``ttp`` class.

Compiling templates
-------------------

.. code-block:: go

   func CompileTemplate(templateText string) (*CompiledTemplate, error)
   func CompileTemplateWithOptions(templateText string, options *CompileOptions) (*CompiledTemplate, error)
   func ValidateTemplate(templateStr string) error

   func (ct *CompiledTemplate) GetWarnings() []string

``ValidateTemplate`` only checks that the text has a ``<template>`` or
``<group>`` tag (`#245 <https://github.com/roc-ops/gottp/issues/245>`_); to
check a template, use ``CompileTemplate`` and ``GetWarnings()``.

A ``CompiledTemplate`` is immutable and safe for concurrent use.
``CompileOptions.Functions`` adds custom functions to the compiled template
(see `Custom functions`_).

A broken function call (an unterminated quote, a positional argument after a
keyword one, ...) is a compile error. Problems gottp can work around are
warnings instead, such as an unknown function name. Call ``GetWarnings()``
after compiling to see them.

A Python TTP function gottp doesn't support gives a warning only in the
``functions=`` or ``chain=`` form, and only for the group functions ``lookup``
and ``str_to_unicode`` and the output function ``validate``. The same functions written as attributes
(``<group lookup="...">``, ``<output validate="x"/>``) are skipped with no
warning (`#251 <https://github.com/roc-ops/gottp/issues/251>`_). Group
``functions="validate(...)"`` gives no warning either, but it isn't TTP's: it
adds ``_validation_valid_`` and ``_validation_errors_`` where TTP adds
``valid`` (or ``result=``), ``info=`` and ``errors=``
(`#259 <https://github.com/roc-ops/gottp/issues/259>`_). The ``validate=``
attribute isn't applied (`#114 <https://github.com/roc-ops/gottp/issues/114>`_).

The output function ``validate_yangson`` and ``format="n2g"`` aren't ported
either. They aren't skipped: the template compiles with a warning, and the
parse fails (`#276 <https://github.com/roc-ops/gottp/issues/276>`_,
`#277 <https://github.com/roc-ops/gottp/issues/277>`_).

A ``|`` inside quotes splits the function chain, as in TTP. If a piece can't be
read, as in ``replace("a|b", "x")``, that is a compile error; its message
points to a warning, which you can't read because the compile failed. If the
pieces can be read (``replace("a|b","x")``, with no space), the template
compiles with warnings for them.

Parsing
-------

.. code-block:: go

   type Inputs map[string]string        // input name -> text
   type Vars map[string]interface{}

   func (ct *CompiledTemplate) Parse(inputs Inputs, vars Vars, options *ParseOptions) (interface{}, error)
   func (ct *CompiledTemplate) ParseWithValidation(inputs Inputs, vars Vars, options *ParseOptions) (*ParseResult, error)
   func (ct *CompiledTemplate) ParseStream(
       inputs Inputs,
       vars map[string]interface{},
       options *ParseOptions,
       fn func(record map[string]interface{}, srcRange [2]int, groupPath string) error,
   ) error

   type ParseOptions struct {
       YANGModules     *YANGModules
       EnableSourceMap bool
       Lookups         map[string]map[string]interface{}
       Vars            map[string]interface{}
       Functions       *Functions
       Structure       string // "", StructureList ("list") or StructureDictionary ("dictionary")
   }

   type ParseResult struct {
       Data              interface{}
       ValidationResults map[string]*yang.ValidationResult // by group name
       SourceMap         *SourceMap
       KeyFields         map[string][]string
   }

   func (ct *CompiledTemplate) HasChildTemplates() bool
   func (ct *CompiledTemplate) TemplateNames() []string

``Parse`` returns the results only. Each ``Inputs`` key holds one input, so
use the Python-compatible API to add several inputs under one name.

A template with child ``<template>`` tags (or several top-level
``<template>`` tags) gives one result per child template, as Python TTP's
``result()`` does: ``Parse`` returns a ``[]interface{}`` with one item per
child, in template order, each that child's results (see
:doc:`Template Tag/Template Tag`). ``ParseOptions.Structure`` picks the
shape of TTP's ``result(structure=...)`` for any template:

* ``""`` (the default): a template's results as they are, or the list of its
  child templates' results. A top template with groups of its own adds its
  own results as the last item, after the children's, where TTP has none.
* ``"list"``: a list with one item per template, also for a template without
  child templates (one item).
* ``"dictionary"``: a ``map[string]interface{}`` from template name to
  results. ``TemplateNames`` lists the names: the template's ``name``
  attribute (``_root_template_`` without one), or each child's ``name``, or
  its index among the child templates when it has none, then, for a top
  template with groups of its own, the top template's name, whose results
  never replace a child's of that name.

``HasChildTemplates`` tells whether ``Parse`` gives one item per child
template: code written for a template without child templates should
check it, since the results are an ``interface{}`` either way.

For child templates, ``ParseWithValidation`` prefixes each
``ValidationResults`` key with the child's name and ``/`` (``"t1/interfaces"``),
merges the children's ``KeyFields``, and merges their source maps: each
``MatchMapping`` has the child's name in ``Template`` and a ``ResultPath``
in that child's results. ``ParseStream`` streams each child template in
turn, and refuses the template before calling ``fn`` when any child can't
stream.

Variable precedence is: template ``<vars>`` < the ``vars`` argument <
``ParseOptions.Vars``. Runtime ``Lookups`` override ``<lookup>`` tables with the
same name.

``ParseWithValidation`` also fills ``ValidationResults`` (YANG validation of
groups with a ``yang=`` attribute, when ``YANGModules`` is set) and
``SourceMap`` (when ``EnableSourceMap`` is true). ``Parse`` never validates
YANG, even when ``YANGModules`` is set.

``ParseStream`` calls ``fn`` once per record instead of building the whole
result, which bounds memory on large inputs. Templates that need the whole
result (for example ``yang=`` groups when ``YANGModules`` is set) return a
``*TemplateNotStreamableError`` before ``fn`` is called;
``errors.Is(err, ErrTemplateNotStreamable)`` matches it. ``WhyNotStreamable(ct)``
gives the reasons up front, except the ``yang=`` refusal, which depends on
``ParseOptions``: for a ``yang=`` group ``WhyNotStreamable`` returns
``true, []``, but ``ParseStream`` refuses the template when ``YANGModules`` is
set.

.. code-block:: go

   func WhyNotStreamable(c *CompiledTemplate) (streamable bool, reasons []string)

Saving compiled templates
-------------------------

.. code-block:: go

   func SaveCompiledTemplate(ct *CompiledTemplate, format string) ([]byte, error)
   func LoadCompiledTemplate(data []byte, format string) (*CompiledTemplate, error)

   // The same, with a typed format: FormatGob, FormatJSON or FormatYAML.
   func SaveCompiledTemplateToBytes(ct *CompiledTemplate, format SerializationFormat) ([]byte, error)
   func LoadCompiledTemplateFromBytes(data []byte, format SerializationFormat) (*CompiledTemplate, error)

``format`` is ``"gob"``, ``"json"`` or ``"yaml"``. These functions work on
bytes; writing them to a file (or embedding them with ``//go:embed``) is up to
you. A template saved as YAML loses integers beyond 64 bits.

Lookup tables
-------------

.. code-block:: go

   func LoadLookupFromJSON(name string, data []byte) (map[string]map[string]interface{}, error)
   func LoadLookupFromYAML(name string, data []byte) (map[string]map[string]interface{}, error)
   func LoadLookupFromCSV(name string, data []byte, keyColumn string) (map[string]map[string]interface{}, error)
   func LoadLookupsFromJSON(data []byte) (map[string]map[string]interface{}, error)
   func MergeLookups(lookups ...map[string]map[string]interface{}) map[string]map[string]interface{}

Pass the result as ``ParseOptions.Lookups``.

Custom functions
----------------

.. code-block:: go

   type Functions struct {
       Match  map[string]MatchFunc
       Group  map[string]GroupFunc
       Output map[string]OutputFunc
       Input  map[string]InputFunc
       Macro  map[string]MacroFunc
   }

   type MatchFunc  func(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)
   type GroupFunc  func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)
   type MacroFunc  func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)
   type InputFunc  func(data string, args []string, kwargs map[string]interface{}) (string, bool, error)
   type OutputFunc func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)

Functions in ``CompileOptions.Functions`` are part of the compiled template.
Functions in ``ParseOptions.Functions`` apply to one call. Precedence is:
built-in < ``CompileOptions`` < ``ParseOptions``. A ``Macro`` function takes a
record, so call it from a group (``macro="name"`` or
``functions="macro('name')"``). A match variable's ``macro("name")`` passes a
single value, which a ``MacroFunc`` rejects; use a ``MatchFunc`` for that.

``CompiledTemplate.NewRuntime().GetMacroRegistry().RegisterGoMacro(...)`` is an
older way to add Go macros; use ``Functions.Macro`` instead.

YANG
----

.. code-block:: go

   type YANGModules struct {
       Modules map[string]string // name -> module or submodule text
       Files   []string
       URLs    []string
   }

See :doc:`YANG Validation <YANG Validation>`.

Python-compatible API
---------------------

.. code-block:: go

   func NewParser() *PythonParser

   func (p *PythonParser) AddTemplate(template string) error
   func (p *PythonParser) AddInput(data, inputName string)
   func (p *PythonParser) AddVars(vars Vars)
   func (p *PythonParser) Parse() error
   func (p *PythonParser) Result() []interface{}
   func (p *PythonParser) ResultDictionary() map[string]interface{}
   func (p *PythonParser) ClearInput()
   func (p *PythonParser) ClearResult()

Note the argument order of ``AddInput``: the data comes first, then the input
name. ``AddInput`` with a name that was already added keeps both inputs, as TTP
does. ``AddInput`` adds the data to every template, child templates included,
as TTP's ``add_input(template_name="_all_")`` does.

``Result`` has one item per template, as TTP's ``result()``: a template with
child ``<template>`` tags adds one item per child. ``ResultDictionary`` keys
the same results by template name, as ``result(structure="dictionary")``.

Example
-------

.. code-block:: go

   package main

   import (
       "encoding/json"
       "fmt"

       "github.com/roc-ops/gottp"
   )

   const template = `<group name="interfaces">
   interface {{ interface }}
   </group>`

   func main() {
       // Stateless API
       compiled, err := gottp.CompileTemplate(template)
       if err != nil {
           panic(err)
       }
       result, err := compiled.Parse(gottp.Inputs{"Default_Input": "interface Loopback0"}, nil, nil)
       if err != nil {
           panic(err)
       }
       out, _ := json.Marshal(result)
       fmt.Println(string(out)) // [{"interfaces":{"interface":"Loopback0"}}]

       // Python-compatible API
       parser := gottp.NewParser()
       if err := parser.AddTemplate(template); err != nil {
           panic(err)
       }
       parser.AddInput("interface Loopback0", "Default_Input")
       if err := parser.Parse(); err != nil {
           panic(err)
       }
       out, _ = json.Marshal(parser.Result())
       fmt.Println(string(out)) // [[{"interfaces":{"interface":"Loopback0"}}]]
   }
