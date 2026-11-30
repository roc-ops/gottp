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
   func ValidateTemplateWithOptions(templateStr string, options *CompileOptions) (warnings []string, err error)

   func (ct *CompiledTemplate) GetWarnings() []string

``ValidateTemplate`` compiles the template and returns ``CompileTemplate``'s
error, or nil. ``ValidateTemplateWithOptions`` compiles it as
``CompileTemplateWithOptions`` does and also returns the warnings
``GetWarnings()`` would give. Neither parses, so no output, returner or
function runs, and a Starlark macro's top-level ``print`` prints nothing. The
compile still reads the files ``<extend>`` and ``include=`` name; set
``CompileOptions.Sandbox`` for template text from an untrusted source.

A ``CompiledTemplate`` is immutable and safe for concurrent use.
``CompileOptions.Functions`` adds custom functions to the compiled template
(see `Custom functions`_).

``CompileOptions.Vars`` are variables the template is compiled with, as
Python TTP builds a template with ``ttp(vars=...)``: a match variable's
``chain("name")`` and ``re("NAME")``, which are read when the template
compiles, can name them. Variables passed only to ``Parse`` can't. They are
every parse's variables too, under the template's ``<vars>``.

A broken function call (an unterminated quote, a positional argument after a
keyword one, ...) is a compile error. Problems gottp can work around are
warnings instead, such as an unknown function name. Call ``GetWarnings()``
after compiling to see them.

A Python TTP function gottp doesn't support, the group function
``str_to_unicode``, gives a warning in the ``functions=`` or ``chain=`` form
and as an attribute (``<group str_to_unicode="">``,
`#251 <https://github.com/roc-ops/gottp/issues/251>`_).

The Cerberus functions (group ``validate`` and ``cerberus``, output
``validate``) check their schema when the template compiles: a schema
Cerberus rejects, one with Python code gottp's ``<vars>`` can't hold, one
and one with a ``regex`` gottp's regex engine can't run fail the compile.
A record whose renamed fields would depend on its field order (two fields
of a rename chain or collision) fails the parse. A schema passed to
``Parse`` is checked when the function first runs, the same way; its dicts
keep no order, so it also fails where the order of a field's rules could
change the result. A template saved by an older gottp, which doesn't keep
its ``<vars>`` dicts' order, fails the parse where that order matters:
recompile it from its text.

``format="n2g"`` draws yEd diagrams; its draw.io module, ``algo`` layouts,
SVG nodes and other N2G methods aren't ported. They aren't skipped: the
template compiles with a warning, and the parse fails
(`#277 <https://github.com/roc-ops/gottp/issues/277>`_).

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
       KeyOrder        *KeyOrder // records the results' key order (see below)
   }

   type ParseResult struct {
       Data              interface{}
       ValidationResults map[string]*yang.ValidationResult // by group name
       SourceMap         *SourceMap
       KeyFields         map[string][]string
       KeyOrder          *KeyOrder // nil when the parse recorded none
   }

   func NewKeyOrder() *KeyOrder
   func (o *KeyOrder) Keys(m map[string]interface{}) []string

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
* ``"flat_list"``: the ``"list"`` results flattened into one list, as TTP's
  ``result(structure="flat_list")``: a template's results that are a list add
  their items, an item that is a list (one input's results) adds its own
  items, and any other result is added as it is.

``HasChildTemplates`` tells whether ``Parse`` gives one item per child
template: code written for a template without child templates should
check it, since the results are an ``interface{}`` either way.

For child templates, ``ParseWithValidation`` prefixes each
``ValidationResults`` key with the child's name and ``/`` (``"t1/interfaces"``;
a child whose name an earlier child has, or the top template's own results
when a child has its name, uses its name, ``#`` and its index among the
children, ``"t1#2/interfaces"``, so no child's entries replace another's),
merges the children's ``KeyFields``, and merges their source maps: each
``MatchMapping`` has the child's name in ``Template`` and a ``ResultPath``
in that child's results. Every child is parsed before any child's
``<output>`` tags run, as in TTP. ``ParseStream`` streams each child template in
turn, and refuses the template before calling ``fn`` when any child can't
stream.

Variable precedence is: ``CompileOptions.Vars`` < template ``<vars>`` < the
``vars`` argument < ``ParseOptions.Vars``. Runtime ``Lookups`` override ``<lookup>`` tables with the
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

The results are Go maps, which keep no order, so a parse records the order
Python TTP's dicts have their keys in beside them (#414): a ``KeyOrder``.
``KeyOrder.Keys(m)`` returns ``m``'s keys in that order (a new slice), or
sorted for a map the parse didn't record (one the caller made). TTP's order
is the order its ``_results_class`` adds the keys, which is not the
template's line order: with ``interface {{ interface }}`` and
`` ip address {{ ip }} {{ mask }}`` it is ``ip``, ``mask``, ``interface``
(a later line's keys come first; a ``joinmatches`` line's last; then the
defaults, then the keys group functions add). The parse's outputs and
macros use it (jinja2, csv, tabulate, ``dict_to_list``, Python's ``str()``
of the results, ...). A parse records it when the template has outputs or
macros, or functions whose results depend on it (``to_str`` or ``sformat``
of a lookup's or a variable's dict, a group's ``sformat``, ``validate`` or
``expand``), which show it, so ``Parse`` gives the ``PythonParser``'s
results; for any other, pass ``ParseOptions.KeyOrder``
(``NewKeyOrder()``) to get it, which costs memory for every record.
``ParseResult.KeyOrder`` is the parse's, or nil when it recorded none.
``ParseStream`` keeps a record's order in ``ParseOptions.KeyOrder`` while
``fn`` has the record, and drops it after, with that of every dict that left
a record (a dict a macro replaced, a dropped record), so the stream stays
bounded. A parse keeps the order of its results' maps only, and a
``KeyOrder`` keeps them alive while it is reachable. One ``KeyOrder`` may
serve parses that run concurrently. A compiled template saved by a gottp
before v0.3 has the order only of the ``<vars>`` and ``<lookup>`` dicts a
function read it of: loading one warns, and the results' copies of its other
dicts have their keys sorted until it is recompiled from its text.

.. code-block:: go

   ko := gottp.NewKeyOrder()
   res, err := ct.Parse(inputs, nil, &gottp.ParseOptions{KeyOrder: ko})
   // ...
   for _, k := range ko.Keys(record) { // "ip", "mask", "interface"
       fmt.Println(k, record[k])
   }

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
       Match     map[string]MatchFunc
       Group     map[string]GroupFunc
       Output    map[string]OutputFunc
       Input     map[string]InputFunc
       Macro     map[string]MacroFunc
       Formatter map[string]FormatterFunc // an output's format=
       Returner  map[string]ReturnerFunc  // an output's returner=
       Variable  map[string]VariableFunc  // a template variable getter
   }

   type MatchFunc     func(value interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)
   type GroupFunc     func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)
   type MacroFunc     func(data map[string]interface{}, args []string, kwargs map[string]interface{}) (map[string]interface{}, bool, error)
   type InputFunc     func(data string, args []string, kwargs map[string]interface{}) (string, bool, error)
   type OutputFunc    func(data interface{}, args []string, kwargs map[string]interface{}) (interface{}, error)
   type FormatterFunc func(data interface{}, kwargs map[string]interface{}) (interface{}, error)
   type ReturnerFunc  func(data interface{}, kwargs map[string]interface{}) error
   type VariableFunc  func(data, dataName string) (interface{}, error)

A custom group function gets a call's positional arguments in ``args`` and
its keyword arguments in ``kwargs``, as TTP calls ``func(data, *args,
**kwargs)``: ``<group myFun="upper=True">`` and
``functions="myFun(upper=True)"`` call it with no ``args`` and
``kwargs["upper"] == true``. Two things differ from TTP, because ``args``
is a ``[]string``:

- a positional argument arrives as its text, Python's ``str()`` of the
  value (``myFun(2, None, True)`` gives ``"2"``, ``"None"`` and
  ``"True"``), where a keyword argument is a Python value (``2``, ``nil``,
  ``true``, a ``[]interface{}`` or a ``map[string]interface{}``);
- ``kwargs`` also holds the template's variables (``<vars>``,
  ``CompileOptions.Vars`` and the variables the parse passes), under the
  call's keyword arguments, as gottp's custom group functions always got
  them. TTP passes only the call's keyword arguments.

Each call gets its own ``args`` and ``kwargs``, with copies of their lists
and dicts, so a function may change them, also while other goroutines
parse with the same compiled template.

``Formatter``, ``Returner`` and ``Variable`` are Python TTP's
``add_function`` scopes ``formatters``, ``returners`` and ``variable``. A
formatter runs for an output whose ``format=`` names it (``"raw"`` for an
output without ``format=``, TTP's default) and gets the output's data and
its attributes as TTP's output object keeps them (``**self.attributes``):
the defaults ``returner``, ``format`` and ``load``, every setting of the tag
and its body, with ``returner``, ``path`` and ``headers`` as lists,
``format_attributes`` as ``{"args": [...], "kwargs": {...}}`` and
``condition`` as its list of arguments. Its value replaces the data. A
returner runs for each output whose ``returner=`` list names it, with the
formatted value and the same attributes. A variable getter runs for each
input datum on a ``<vars>`` variable whose value is its name
(``<vars>host = "myGetter"</vars>``), with the datum's text and name (its
file's path, or ``"text_data"``); a falsy value leaves the variable
undefined. Each replaces a built-in of its name (``terminal``,
``gethostname``, ...), and ``Sandbox`` allows it whatever its name. An
error from any of them fails the parse; TTP logs a failing getter and goes
on.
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
   func NewParserWithOptions(options *ParserOptions) *PythonParser

   func (p *PythonParser) AddTemplate(template string) error
   func (p *PythonParser) AddTemplateWithOptions(template string, options *TemplateOptions) error
   func (p *PythonParser) AddInput(data, inputName string) error
   func (p *PythonParser) AddInputWithOptions(data string, options *InputOptions) error
   func (p *PythonParser) SetInput(data string, options *InputOptions) error
   func (p *PythonParser) ClearInput(templateNames ...string)
   func (p *PythonParser) AddVars(vars Vars)
   func (p *PythonParser) AddLookup(name string, options *LookupOptions) error
   func (p *PythonParser) AddFunction(fn interface{}, scope, name string) error
   func (p *PythonParser) Parse() error
   func (p *PythonParser) Result() []interface{}
   func (p *PythonParser) ResultDictionary() map[string]interface{}
   func (p *PythonParser) ResultWithOptions(options *ResultOptions) (interface{}, error)
   func (p *PythonParser) KeyOrder() *KeyOrder // the results' key order, recorded for every parse
   func (p *PythonParser) ClearResult(templateNames ...string)
   func (p *PythonParser) TemplateNames() []string
   func (p *PythonParser) GetWarnings() []string
   func (p *PythonParser) GetTemplate() string
   func (p *PythonParser) GetInputLoad() map[string]map[string]interface{}

   type ParserOptions struct {
       Sandbox  bool
       Vars     Vars   // ttp(vars=...)
       BasePath string // ttp(base_path=...)
   }
   type TemplateOptions struct {
       Name    string   // template_name; RootTemplateName when empty
       Filters []string // filters
   }
   type InputOptions struct {
       InputName    string   // input_name; DefaultInputName when empty
       TemplateName string   // template_name; RootTemplateName when empty, AllTemplates for every one
       Groups       []string // groups; every group when empty
   }
   type LookupOptions struct {
       TextData, Include, Load, Key string
   }
   type ResultOptions struct {
       Templates  []string
       Structure  string // "list" (default), "dictionary" or "flat_list"
       Format     string // output keyword arguments: run an output on each template's results
       Returner   string // "self" unless set
       Functions  string
       Attributes map[string]string // other <output> attributes
   }

   const DefaultInputName = "Default_Input"
   const RootTemplateName = "_root_template_"
   const AllTemplates = "_all_"

``PythonParser`` works as TTP's ``ttp`` class, method for method:

======================================================  =========================================================
TTP                                                     gottp
======================================================  =========================================================
``ttp(vars=v, base_path=b)``                            ``NewParserWithOptions(&ParserOptions{Vars: v, BasePath: b})``
``ttp(template=t, data=d)``                             ``AddTemplate(t)``, then ``AddInputWithOptions(d, &InputOptions{TemplateName: AllTemplates})``
``add_template(t, template_name, filters)``             ``AddTemplateWithOptions(t, &TemplateOptions{...})``
``add_input(d, input_name, template_name, groups)``     ``AddInputWithOptions(d, &InputOptions{...})``
``set_input(...)``                                      ``SetInput(d, &InputOptions{...})``
``clear_input(template_name)``                          ``ClearInput(names...)``
``add_vars(v)``                                         ``AddVars(v)``
``add_lookup(name, text_data, include, load, key)``     ``AddLookup(name, &LookupOptions{...})``
``add_function(fun, scope, name)``                      ``AddFunction(fn, scope, name)``
``parse()``                                             ``Parse()``
``result(templates, structure, format=..., ...)``       ``ResultWithOptions(&ResultOptions{...})``
``clear_result(templates)``                             ``ClearResult(names...)``
``get_template()``                                      ``GetTemplate()``
``get_input_load()``                                    ``GetInputLoad()``
======================================================  =========================================================

As in TTP, each template keeps its own inputs, variables, lookups and results:

* An input goes to the templates already added whose name is
  ``InputOptions.TemplateName``: ``RootTemplateName`` by default, and always
  for ``AddInput``. A template with a ``name`` attribute, and child
  ``<template>`` tags, get an input only when it names them or
  ``AllTemplates``. An input added before any template is parsed by none.
  ``GetWarnings`` reports an input that went to no template.
* Variables added before a template are its defaults, which its ``<vars>``
  override; variables added after override its ``<vars>``.
* A lookup goes to the templates already added, and replaces a template's
  ``<lookup>`` of the name.
* Each ``Parse`` adds its results to those of earlier parses, until
  ``ClearResult``; a template with ``results="per_template"`` keeps the last
  parse's. A template's outputs run on all its results.
* ``ClearInput`` also clears the data of the templates' ``<input>`` tags and
  group ``input=`` files.

Note the argument order of ``AddInput``: the data comes first, then the input
name. An input added again under the same name is parsed after the earlier
one, unless it is the same text or file, as TTP does. As in TTP, data that is
the path of a file or directory adds the file's text, or each file's in the
directory (sorted by name); a parser made with ``ParserOptions.Sandbox`` takes
data only as text.

``AddFunction`` takes a ``MatchFunc``, ``GroupFunc``, ``InputFunc``,
``OutputFunc``, ``MacroFunc``, ``FormatterFunc``, ``ReturnerFunc`` or
``VariableFunc`` for the scopes ``"match"``, ``"group"``, ``"input"``,
``"output"``, ``"macro"``, ``"formatters"``, ``"returners"`` and
``"variable"`` (see `Custom functions`_). A Go func has no name, so ``name``
is required.

``ParserOptions.BasePath`` is the ``base_path`` of every template added
without a ``base_path`` attribute. As in TTP it goes before each ``<input>``
url and group ``input=`` path as text (``base_path + url``), so end it with
``/``; child templates get it from their parent.

``GetTemplate`` returns the templates' text after their ``<extend>`` tags
are expanded, as TTP's ``get_template``: each written as Python's
ElementTree writes it (comments dropped, ``<tag />`` for an empty tag), a
template with child templates as its children's texts, joined with
``"\n"``. A template that isn't one ``<template>`` element is wrapped as TTP
wraps it, ``"<template>\n" + text + "\n</template>"``, an element an
``<extend>`` adds keeps the text after it in its own file, and the blank
text after an ``<extend>`` tag is left out, as TTP drops it. Where gottp's
``<extend>`` keeps template lines that TTP drops (the lines after the tag,
see ``test/comparison/KNOWN_DIFFERENCES.md``), they are written.
``GetInputLoad`` returns ``{template: {input: parameters}}``: the
parameters each ``<input>`` tag's body loaded as (``{"k": 1}`` for
``<input name="I" load="yaml">k: 1</input>``), or an empty map for an input
without (``load="text"``, or one ``AddInput`` added) and for each path a
top-level group's ``input=`` names, which TTP adds as an input. The maps
are copies. ``ResultWithOptions`` runs its output as an ``<output>`` tag with
those attributes would, with the template's macros and functions.

``Result`` has one item per template, as TTP's ``result()``: a template with
child ``<template>`` tags adds one item per child. ``ResultDictionary`` keys
the same results by template name, as ``result(structure="dictionary")``.

TTP's ``parse(one, multi)`` pick single or multiple processes; gottp parses
in the calling goroutine. ``add_function``'s ``add_ttp`` has no counterpart
yet. ``ttp()``'s ``dynamic_path_key_to_int`` is
``ParserOptions.DynamicPathKeyToInt`` (``ParseOptions.DynamicPathKeyToInt``
for ``CompiledTemplate``): the Go results keep string keys (an int's
decimal text, ``"7"`` for ``007``, as TTP's json writes it), and the json,
yaml, pprint, table, csv and tabulate formatters, and the terminal and file
returners without a format, write the keys TTP makes ints as ints. Where
TTP shows a dict in its insertion order (Python's ``str()``, a ``key=``
column's rows, yaml of a dict with int and str keys), its keys, int and
str, are in the order the parse added them (the results' key order).

As in TTP, a template picks its variable getters when it is added: a
variable from ``ParserOptions.Vars`` or ``AddVars`` before ``AddTemplate``
that names a getter is a getter, a value ``AddVars`` adds after it is used
only when the template's getter of that name finds nothing, and a custom
getter ``AddFunction`` adds after ``AddTemplate`` is not one for that
template.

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
