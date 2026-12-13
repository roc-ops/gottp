Differences from Python TTP
===========================

GoTTP reads TTP templates and aims to give the same results as Python TTP
0.10.1. Most templates work unchanged. This page summarises where gottp
differs. The complete list, with test pointers, is
`test/comparison/KNOWN_DIFFERENCES.md <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md>`_. Each item below links its
entry there.

For current pass counts against TTP's own test suite, see
`test/ttpsuite/README.md <https://github.com/roc-ops/gottp/blob/main/test/ttpsuite/README.md>`_.

Run ``GetWarnings()`` on a compiled template you port from TTP. Most
constructs that behave differently in gottp produce a warning there.

API
---

* gottp has no ``ttp`` object. Compile a template once with
  ``CompileTemplate`` and call ``Parse`` as often as you like; a
  ``CompiledTemplate`` is immutable and safe for concurrent use. The
  Python-style ``NewParser()`` API works as ``ttp()`` does, with a method for
  each of its entry points and an option for each constructor argument.
  With ``dynamic_path_key_to_int`` the Go results keep string keys, the
  json, yaml, pprint, table, csv and tabulate formatters and the terminal
  and file returners write the keys TTP makes ints as TTP does (in the
  order they were added, among the str keys, where TTP's dict order
  shows), and anything else that would show them fails the parse
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#dynamic_path_key_to_int-keeps-string-keys-385>`__). TTP's keyword
  arguments go in an options struct, and ``add_function`` takes Go funcs. A
  directory given to ``AddTemplate`` or ``AddInput`` is read in name order,
  where TTP takes the file system's. See :doc:`API reference`.
* ``Parse`` returns one result per input. TTP's ``result()`` wraps that list
  once more, one item per template. For a template with child
  ``<template>`` tags ``Parse`` returns one item per child template, as
  ``result()`` does; ``ParseOptions.Structure`` gives TTP's
  ``structure="list"``, ``"dictionary"`` or ``"flat_list"`` shape for any
  template.
  ``PythonParser.ResultWithOptions`` with a structure other than
  ``list``, ``dictionary`` or ``flat_list`` returns an error, where TTP's
  ``result()`` returns ``None``.
* Errors are Go errors. A function call gottp can't read is a compile error,
  where TTP stops with ``SystemExit`` or ``TypeError``
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#broken-function-calls-are-compile-errors>`__). An unknown
  function name, and an output ``format=`` that names no formatter, is a
  compile warning, where TTP logs it while parsing
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#unknown-function-names-are-compile-warnings>`__).

Not supported
-------------

* Group ``str_to_unicode`` is skipped, with a warning
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#group-str_to_unicode>`__).
* ``lookup(template=...)`` of a later template sees, with the Python-style
  API, that template's results from an earlier ``Parse()`` before its
  outputs ran, where TTP sees them after; with ``CompiledTemplate.Parse`` a
  template's earlier inputs follow sorted input names, not the order they
  were added; the value found is a copy; and a group with a match variable
  ``lookup(template=...)`` or ``lookup(group=...)`` isn't streamable
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#lookup-with-the-template-or-group-source-306>`__).
* Cerberus validation (group ``validate`` and ``cerberus``, output
  ``validate``) fails the compile for a schema Cerberus rejects, where TTP
  raises when the function runs, for a schema with Python code in it (a
  lambda), and for a ``regex`` gottp's regex engine can't run; a record
  whose renamed fields would depend on its field order (two fields of a
  rename chain or collision) fails the parse; a schema passed to ``Parse``
  keeps no order, so it fails the parse where the order of a field's rules
  could change the result; messages that list
  a record's keys or a set's items can list them in another order
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#cerberus-validation>`__).
* The ``n2g`` formatter draws yEd diagrams (``module="yed"``, ``method``
  ``from_list`` or ``from_dict``) as N2G does, byte for byte. The draw.io
  module, ``algo`` layouts, SVG nodes (a node's ``pic``) and other N2G
  methods aren't ported: the template compiles with a warning and the parse
  fails (`#277 <https://github.com/roc-ops/gottp/issues/277>`_;
  `details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#the-n2g-formatter-277>`__).
* Output ``validate_yangson`` gives yangson's verdicts where gottp can
  decide them, but its ``exception`` texts are the last line of TTP's
  traceback, and what
  gottp can't decide as yangson does (an ``instance-identifier`` value, a
  ``deviation`` it can't apply as yangson does, ``md:annotation``
  metadata, ...) fails the parse
  (`#397 <https://github.com/roc-ops/gottp/issues/397>`_;
  `details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#output-validate_yangson-276>`__).
* Output ``deepdiff`` gives a type in ``type_changes`` as text
  (``"<class 'int'>"``) and fails the parse for DeepDiff arguments it
  doesn't port
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#output-deepdiff-type-names-key-order-and-unported-arguments>`__).
* ``format="jinja2"`` renders a subset of Jinja2 and fails on the rest
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#jinja2-formatter>`__).
* A dict of the results has its keys in TTP's order wherever an output
  shows it (jinja2, csv, tabulate and table cells, ``dict_to_list``,
  Python's ``str()`` of the results, syslog, ``deepdiff``,
  ``validate_yangson``, macros) (`#414 <https://github.com/roc-ops/gottp/issues/414>`_),
  but a dict whose order gottp doesn't know, such as one passed to the
  parse or made by a custom function, has its keys sorted, and so do the
  keys one group function adds in one call; a template whose results
  don't show the order (no outputs, macros, or functions such as
  ``to_str`` or ``sformat`` of a lookup's dict) records none unless
  ``ParseOptions.KeyOrder`` asks for it, and gives the same results
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#dict-key-order-414>`__).
* An ``<input>``'s ``url``, a group's ``input=`` and ``AddTemplate`` read
  files as TTP does, with a directory's files in name order (TTP takes the
  file system's order); a ``url`` that names no file or directory fails the
  parse, where TTP parses the path as text; and ``extensions="txt,log"``
  is two extensions, where TTP reads one
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#files-that-input-url-a-groups-input-and-addtemplate-read>`__).
* gottp doesn't run ``language="python"`` macros (`#104 <https://github.com/roc-ops/gottp/issues/104>`_;
  `details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#languagepython-macros-dont-run-104>`__). Starlark is
  the default and runs most TTP macro code.

Macros
------

* A ``<macro>`` without ``language`` is Starlark with Python built-ins and some
  Python-only syntax added, ``is``, ``**`` and set literals among it
  (`#364 <https://github.com/roc-ops/gottp/issues/364>`_); ``is`` with a str
  or number literal fails the compile, as CPython warns there. Chained
  comparisons and assignments, unpacking, ``del x[k]`` and ``assert`` run
  (`#377 <https://github.com/roc-ops/gottp/issues/377>`_); a chained
  assignment whose target needs a rewrite of its own
  (``d[2 ** 2] = n = 0``) fails the compile. A loop's ``else``, starred
  targets, ``del x`` and the walrus operator ``:=`` run
  (`#407 <https://github.com/roc-ops/gottp/issues/407>`_); f-strings,
  ``import``, ``try``, ``with``, ``class``, ``global`` and ``nonlocal`` still
  fail to compile. A generator expression
  computes all its items at once, and one that isn't a call's argument
  (``g = (x for x in y)``) fails the compile (`#228 <https://github.com/roc-ops/gottp/issues/228>`_;
  `details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#starlark>`__).
* Starlark's ``str()``, ``repr()``, ``%``, ``str.format``, ``len()``, string
  indexing and slicing, and ``type(x) == str`` follow Python
  (`#332 <https://github.com/roc-ops/gottp/issues/332>`_,
  `#341 <https://github.com/roc-ops/gottp/issues/341>`_), as do ``type(x)``,
  ``print`` and ``%=`` (`#367 <https://github.com/roc-ops/gottp/issues/367>`_);
  ``type(x) == "dict"`` is still ``True``, for macros written for gottp
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#starlark>`__).
* A macro's ``data`` has its keys in TTP's order, the dicts inside it too
  (`#376 <https://github.com/roc-ops/gottp/issues/376>`_,
  `#410 <https://github.com/roc-ops/gottp/issues/410>`_); a JavaScript
  object puts integer-like keys first, as JavaScript does
  (`#409 <https://github.com/roc-ops/gottp/issues/409>`_).
* A macro whose result holds itself fails the parse
  (``ErrMacroCyclicResult``), where TTP keeps the cycle
  (`#396 <https://github.com/roc-ops/gottp/issues/396>`_); so does a parse
  where a result holds a shared dict a macro made hold itself. A shared
  dict's cycle that no result holds is kept, as in TTP.
* A JavaScript macro's edit of a dict the records share (a lookup's result)
  reaches only its own record; a Starlark macro's reaches every record, as in
  TTP (`#383 <https://github.com/roc-ops/gottp/issues/383>`_).
* A macro's changes to its block's globals last for one ``Parse``; in TTP they
  carry over to the next parse of the same parser (`#190 <https://github.com/roc-ops/gottp/issues/190>`_).
* Each macro call has limits (``MacroLimits``): recursion fails past about
  1,000 calls, as Python's does, and with ``Sandbox`` a call fails after
  100,000,000 Starlark steps or 2 s and a parse after 30 s, where TTP has no
  limit; ``ParseSteps``, ``ParseTimeout`` and ``ParseOptions.Context`` bound a
  whole parse (`#363 <https://github.com/roc-ops/gottp/issues/363>`_)
  (`#330 <https://github.com/roc-ops/gottp/issues/330>`_;
  `details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#macro-limits-330>`__).
* ``_ttp_`` holds ``vars``, ``global_vars``, ``macro`` and
  ``python_major_version``, read-only, in Starlark and JavaScript macros, but
  not TTP's functions or Python objects; ``global_vars`` last for one
  ``Parse``, shared by its child templates, where TTP's last for the process
  (`#206 <https://github.com/roc-ops/gottp/issues/206>`_, `#331 <https://github.com/roc-ops/gottp/issues/331>`_,
  `#339 <https://github.com/roc-ops/gottp/issues/339>`_; `details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#_ttp_-in-macros-206>`__).
* JavaScript macros are a gottp extension; TTP has none
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#javascript-languagejs-gottp-extension>`__).

Matching and regexes
--------------------

* Regexes are read as Python's and translated to Go's RE2. Backreferences,
  lookaround, conditional and atomic groups, possessive quantifiers and a
  ``\N{name}`` escape with a Unicode name alias or a Hangul syllable name fail
  the compile (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#regex-constructs-re2-cant-express-151>`__).
  ``\p{...}``, ``\P{...}``, ``\z``, ``(?<name>...)`` and mid-regex
  ``(?i)``/``(?m)``/``(?s)`` are kept from Go
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#go-regex-syntax-python-rejects-gottp-extension-151>`__).
  A quantified group that can match empty and tries an empty match first, such
  as ``(?:|a)+`` or ``(\s*|-)+``, fails the compile, since Python ends the
  repetition at the empty match; one that tries a non-empty match first, such as
  ``(a|)+``, matches as in Python but captures its last non-empty iteration,
  where Python captures a last empty one, so a ``resub`` or ``resuball``
  replacement that names such a group in a greedy repetition without a
  maximum fails
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-repeated-group-that-can-match-empty-337>`__).
* A scoped ``(?a:...)`` negated category at the start of a regex (``(?a:\S)``)
  finds what Python's regex engine matches; CPython's ``re.search`` skips
  some such matches through a search optimization bug
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#research-and-a-scoped-a-category-at-the-start-of-a-regex-cpython-quirk>`__).
* ``default()`` without a regex matches any text, so it can make a last column
  optional; TTP uses ``WORD``. A ``default()`` column with a regex of its own
  doesn't need the separator before it when TTP's regex, which does, doesn't
  match the line
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#default-without-a-regex-gottp-extension-64>`__).
* ``set()`` after a capturing variable on a line with other text sets the
  variable whenever the line matches, where TTP never sets it; on a line of
  text and ``set()`` variables, the data line's spacing may differ from the
  text's
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#set-on-a-line-with-text-gottp-extension-154>`__).
* Text and variables after a ``set()`` variable on a line with text are
  matched and captured; TTP ends the line's regex at the ``set()`` variable.
  gottp warns once per template
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#text-and-variables-after-a-set-on-a-line-with-text-gottp-extension-213-338>`__).
* A standalone ``{{ _exact_ }}`` or ``{{ _exact_space_ }}`` is an indicator
  that captures nothing; TTP reads it as a variable of that name, with a
  warning once per template
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-standalone--_exact_--or--_exact_space_--gottp-extension-160>`__).
* ``to_ip`` and ``to_net`` return ``ipaddress`` objects whose attributes later
  functions read, as in TTP; once the variable's functions are done the value
  is kept as its text, where TTP keeps the object
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#ipaddress-values-once-a-variables-functions-are-done-deliberate-324>`__).
  ``is_ip``, ``equal``, the lookups, ``record`` and ``macro`` read such a
  value as its text, where TTP's reading drops the match or finds nothing
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#functions-that-read-an-ipaddress-value-as-its-text-gottp-extension-324>`__),
  and ``packed``, ``hosts`` and the other network methods that return
  iterators fail the parse
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#ipaddress-attributes-and-methods-gottp-doesnt-port-324>`__).
* ``resuball``, ``replaceall``, ``rlookup`` and ``gpvlookup`` take a dict's or
  table's keys in its written order, as TTP does, for one written in the
  template; for a dict or table passed to the parse, or a template saved by a
  gottp before v0.3, they fail the parse when the order would change the result
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#dict-and-table-key-order-gottp-doesnt-know-336-369-370>`__).
* A ``<vars>`` or ``<lookup>`` value with a bytes literal (``b"x"``) fails the
  compile, where TTP loads bytes
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#vars-expressions-are-kept-as-text-and-bytes-fail-the-compile-242>`__).
* An ``ini`` read error (an option before any section, a section written twice)
  is a warning, where TTP logs it; both keep what was read before it
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#ini-read-errors-307>`__).
* ``to``, ``notstartswith`` and ``notendswith`` are gottp extensions
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#match-functions-only-gottp-has-gottp-extension>`__).
* ``{{ _start_ | re(...) }}`` matches the ``re()``; TTP ignores it
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#-_start_--re--gottp-extension-136>`__).
* A trailing ``\r`` (CRLF input) is trimmed from each data line
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#carriage-returns-in-crlf-input-deliberate>`__).
* The last line of input data that doesn't end in a newline (an input
  macro's or ``extract_commands``' output) is parsed; TTP's ``run_re`` drops
  the data's last character, and so that line
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#the-last-line-of-input-data-that-doesnt-end-in-a-newline-gottp-extension-321>`__).

Function arguments and type methods
-----------------------------------

* An argument that is a Python expression (``set(1+2)``, ``f"{x}"``) is
  evaluated, as in TTP, for the expressions templates use; one gottp doesn't
  evaluate (a lambda, a comprehension, a set) fails the compile
  (`#272 <https://github.com/roc-ops/gottp/issues/272>`_). An unquoted word
  TTP can't evaluate (``set(auto-decision)``) is its text, with a warning
  (`expressions <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#arguments-that-are-python-expressions-272>`__,
  `unquoted words <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#unquoted-words-python-ttp-cant-evaluate-gottp-extension>`__).
* ``greaterthan``, ``lessthan`` and the lookups' table name read a string
  argument naming a template variable as its value; TTP reads the text
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#greaterthan-lessthan-and-the-lookups-table-name-read-a-template-variable-gottp-extension-327>`__).
* A match variable's ``chain()`` sees the variables the template is built
  with (``CompileOptions.Vars``, ``ParserOptions.Vars``), as TTP's does; a
  variable passed only to ``Parse`` comes too late
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-match-variables-chain-naming-a-variable-given-only-when-parsing-357-372>`__).
* A match variable's ``chain()`` naming a variable whose value is not a
  string or a list of strings (``v = 5``) is dropped with a compile warning,
  and the match is kept, and a tuple value is applied as a list; TTP fails
  to load the template in both cases
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-match-variables-chain-naming-a-variable-that-holds-no-string-or-list-of-strings-843>`__).
* Python type methods: in-place methods (``sort``, ``pop``, ...) and methods
  with no JSON result are not ported; ``get(x)`` is ``dict.get``; dict literal
  keys are strings
  (`in place <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#type-methods-that-change-the-value-in-place-deliberate>`__,
  `no JSON form <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#type-method-results-with-no-json-form>`__,
  `get(x) <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#getx-as-a-match-variable-function>`__,
  `arguments <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#type-method-arguments>`__).

Template variables
------------------

* ``<vars>`` values that are expressions are kept as text, with a warning; a bytes value
  (``b"x"``, a ``yaml`` ``!!binary``) fails the compile (`#242 <https://github.com/roc-ops/gottp/issues/242>`_; `details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#vars-expressions-are-kept-as-text-and-bytes-fail-the-compile-242>`__).
* A ``<lookup>`` or ``<vars>`` ``python`` body gottp can't read (with no
  ``name = value`` line, and not a dict literal) loads nothing, with a
  warning, where TTP evaluates it as Python code
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#python-bodies-gottp-cant-read-247>`__).
* ``include=`` that names no file fails the compile, where TTP loads the
  path's text as data (or, with ``ini``, skips the file and loads only the
  tag's text). A CSV ``key=`` that isn't a header fails the compile in a
  ``<lookup>``, and in ``<vars>`` loads nothing with a warning, where TTP
  loads an empty table or no vars, silently
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#include-that-names-no-file-and-csv-tables-gottp-cant-key-96-250>`__).
* A quoted CSV field that spans lines keeps its newline, which TTP drops
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-csv-field-with-a-newline-keeps-it-250>`__).
* A lookup's result is a copy for each parse (the match and the group
  function's): the matches of one parse share it, as in TTP, but a macro
  that edits it doesn't edit the table, where TTP's edit also shows in later
  parses
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-lookups-result-is-a-copy-for-each-parse>`__).
* ``lookup("a.b")`` finds a lookup named ``a.b`` when there is no lookup
  ``a``, where TTP finds nothing
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#lookup-finds-a-lookup-whose-name-has-a-dot>`__).
* Keys are strings, so the keys ``1`` and ``"1"`` are one key, and a YAML
  mapping with both fails to load
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#keys-that-are-one-python-key-but-two-strings>`__).
* ``<vars>`` values written as JSON (``true``, ``null``) are read, with a
  warning; TTP fails to load them
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#vars-values-that-are-json-not-python-gottp-extension>`__).
* An ``<output>`` body is read with the ``<vars>`` loader, so the
  differences above apply to it too, and a body with a line Python can't run
  still gives the settings gottp can read, with a warning naming the line
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#output-settings-in-the-tag-body-101>`__).

Template structure
------------------

* Input routing: data passed to ``Parse`` under an ``<input>`` tag's name
  replaces the tag's data and keeps its ``groups=``
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#inputs-groups-parse-data-under-an-input-tags-name-and-add_inputgroups-197>`__).
* Child ``<template>`` tags: each child has its own results, inputs, vars,
  lookups, macros and outputs, as in TTP, and the children's results are
  TTP's, in TTP's positions. gottp also parses the root template's own
  groups, with the root's own ``<input>`` data (as a template of their own,
  the last item of the results), sends the data passed to ``Parse`` to every
  child (``AddInput`` sends it where TTP does, except that with the default
  template name it also reaches the root template's own groups, which TTP
  ignores), and keeps a child's own child templates'
  records; TTP drops them
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#child-templates-the-root-templates-own-groups-and-grandchild-templates-197-77>`__).
* A tag TTP doesn't know inside a group (``<td>{{ v }}</td>``, ``<b>``,
  ``<br/>``) is template text, with a warning; TTP reads every tag inside a
  group as a child group
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#tags-ttp-doesnt-know-inside-a-group-gottp-extension-305>`__).
* An unknown group attribute (``Contains=``, ``foo=``) fails the parse with
  ``KeyError`` when the group saves a record, as in TTP, and also warns when
  the template compiles
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#unknown-group-attributes-fail-the-parse-when-a-record-is-saved-298>`__).
* Short tag names (``<g>``, ``<o>``, ``<i>`` and the others) in a data line,
  such as ``<i>`` inside a group, ``<g id="{{ id }}">``, a ``<g>`` among
  ``<svg>`` markup lines or ``<td><i>{{ name }}</i></td>``, and in a
  ``<macro>``, ``<doc>``, ``<input>``, ``<vars>`` or ``<lookup>`` body, are
  template text, with a warning; so are all of them when the rest don't nest
  as XML tags. TTP reads them as tags and fails or gives other results
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#short-tag-names-in-data-lines-gottp-extension-262>`__).
* Tag names not in lower case (``<Group>``, ``<Output>``, ``<I>``) are read
  by the rules of the short tag names, so one in a data line is template
  text, with a warning; TTP reads each as a tag
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#tag-names-not-in-lower-case-in-data-lines-gottp-extension-268>`__).
  ``<extend>`` expansion compares tag names without case, where TTP skips
  an ``<extend>`` inside a ``<Group>``, a ``<Macro>`` for ``macro=`` and
  ``<Group>`` tags in a filter
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#extend-reads-tag-names-in-any-case-gottp-extension-268>`__).
* A group option written twice in different case (``<group Name="x"
  name="y">``) fails to compile; TTP adds the values up
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-group-option-written-twice-in-different-case>`__).
* ``delete`` is a gottp alias of the group function ``del``
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#group-delete-gottp-alias>`__).
* Group ``set(source)`` without a ``target`` reads the record's own
  ``source`` field before taking the text ``source``; TTP sets the text,
  replacing the matched value
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#group-set-of-a-field-the-record-has-gottp-extension>`__).
* A bytes literal argument (``b"x"``) fails the compile; TTP passes the
  bytes, which its functions reject or never match
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#bytes-literal-arguments-deliberate-217>`__).
* ``_headers_`` works in some cases where TTP raises, and has a few extra
  compile errors (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#_headers_-where-ttp-raises-deliberate>`__).
* Group functions after ``itemize`` without a path run on an empty record
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#group-functions-after-itemize-without-a-path>`__).
* ``<extend>`` keeps template content that TTP drops while it expands the tag (the lines after the tag, an
  ``<extend>`` right after one that adds no tags, the tags of a template an extended template extends), and
  expands two cases where TTP fails: an ``<extend>`` inside ``<g>`` or ``<grp>``, and a filtered or in-group
  ``<extend>`` of a template that extends a text-only template
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#extend-keeps-what-ttp-drops-deliberate>`__).

Outputs and numbers
-------------------

* A group's ``output=`` with ``results="per_template"`` and several inputs
  keeps every input's other results in the first item and adds the group's
  output results after it; TTP adds the later inputs' records to the last
  group output result
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#group-specific-outputs-with-resultsper_template>`__).
* A custom output function named ``format`` or ``load`` runs only when a
  setting names it; TTP runs it on every output
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#custom-output-functions-named-format-or-load-266>`__).
* ``<output format="json"/>`` writes TTP's text, but a whole float64 from a Go
  caller is written ``5.0``, and int and float keys sort as strings
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#numeric-types>`__).
* A compiled template saved as YAML loses integers beyond 64 bits
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-compiled-template-saved-as-yaml-loses-integers-beyond-64-bits>`__).
* Group ``to_int`` keeps ``nan`` and ``inf`` as strings
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#group-to_int-with-nan-and-inf-deliberate-72>`__).
* ``geoip_lookup`` is not supported: the compile warns, and a parse that runs
  it fails, naming the function and
  `#698 <https://github.com/roc-ops/gottp/issues/698>`__ (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#geoip-lookup>`__). Loading data from a
  database or an HTTP URL is not available.
* The ``file`` and ``syslog`` returners and the ``excel`` formatter write
  and send what TTP does, with these differences: the time in a filename is
  taken when the output runs rather than when the template loads, so a
  compiled template reused across parses writes a new file each time; a
  filename's ``strftime`` directives are written as macOS writes them on
  every platform, so on Linux, where TTP uses glibc, unknown directives,
  ``%+``, ``%v``, field widths and the ``^`` and ``#`` flags differ; and in
  the browser (js/wasm)
  build ``file`` and ``syslog`` do nothing. The ``excel`` formatter is
  opt-in, ``import _ "github.com/roc-ops/gottp/excel"``, as TTP's needs
  openpyxl installed; without the import a template with ``format="excel"``
  fails to compile
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#file-and-syslog-returners-and-the-excel-formatter-254>`__).
* The ``yaml`` and ``pprint`` formatters write PyYAML's and pprint's text,
  compared value by value, anchors and aliases for a dict the results hold
  twice included, except that an address from ``to_ip`` or ``to_net`` is
  written as a string, where TTP writes its Python ``ipaddress`` object
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#yaml-and-pprint-formatters-263-279>`__).
* The table formatter is compared strictly by ``test/ttpsuite`` (the
  comparison test suite skips it); the n2g formatter is checked against N2G 0.3.3 by ``test/ttpsuite``; ``excel``
  workbooks are compared cell by cell when openpyxl is installed; jinja2 is
  compared template by template with Jinja2 3.1.6; and the tabulate
  formatter is a port of python-tabulate 0.9.0, compared table by table
  (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#output-format-differences>`__).

Other open differences
----------------------

The ``n2g`` formatter's draw.io module and layouts
(`#277 <https://github.com/roc-ops/gottp/issues/277>`_), the MaxMind GeoIP2
lookup behind ``geoip_lookup``
(`#698 <https://github.com/roc-ops/gottp/issues/698>`_) and the other
differences still open are tracked as issues. A standalone
``{{ _exact_space_ }}`` (`#160 <https://github.com/roc-ops/gottp/issues/160>`_)
is a deliberate gottp extension.
See `the list <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#other-open-differences>`__ and the
`Later milestone <https://github.com/roc-ops/gottp/milestone/5>`_.

The comparison test suite also normalises
`float precision <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#float-precision>`__,
`key order <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#dict-key-order-414>`__ and
`error messages <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#error-messages>`__, and notes that
`list order <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#list-ordering>`__ and
`to_unicode <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#unicode>`__ match.

Changed in v0.4.0 to match TTP
------------------------------

v0.4.0 behaves as TTP does here, which can change the results of existing
templates. The
`migration guide <https://github.com/roc-ops/gottp/blob/main/docs/MIGRATION_GUIDE.md#upgrading-from-v030-to-v040>`__
has the details:

* A match variable named after a TTP function (``default``, ``chain``,
  ``set``, ``re``, ``contains``, ``equal`` and the others in TTP's
  ``extract_functions``) runs that function, and the compile warns
  (`#779 <https://github.com/roc-ops/gottp/issues/779>`_).
* A line that captures one variable twice fails the compile (`#781 <https://github.com/roc-ops/gottp/issues/781>`_), and
  so does a tag with the same attribute written twice (`#782 <https://github.com/roc-ops/gottp/issues/782>`_).
* A 0-byte input parses to ``[]`` (`#470 <https://github.com/roc-ops/gottp/issues/470>`_).
* A nested ``chain()`` brings in the inner chain's functions, and a line
  that captures a name and later sets it with ``set()`` never matches
  (`#588 <https://github.com/roc-ops/gottp/issues/588>`_); a line with no text and a ``set()`` variable gives group
  defaults in every case TTP's does (`#580 <https://github.com/roc-ops/gottp/issues/580>`_).
* A text-body tag ends at its first real end tag, not one inside a comment
  or CDATA section (`#582 <https://github.com/roc-ops/gottp/issues/582>`_).
* ``lookup``, ``rlookup`` and ``gpvlookup`` with ``add_field`` naming the
  variable itself give the looked-up value (`#561 <https://github.com/roc-ops/gottp/issues/561>`_).
* ``geoip_lookup`` fails the parse, with a compile warning, rather than
  return placeholder fields (`#427 <https://github.com/roc-ops/gottp/issues/427>`_).

Changed in v0.3.0 to match TTP
------------------------------

Earlier gottp versions differed from TTP here. v0.3.0 behaves as TTP does,
which can change the results of existing templates. The
`migration guide <https://github.com/roc-ops/gottp/blob/main/docs/MIGRATION_GUIDE.md#upgrading-from-v020-to-v030>`__
has the details:

* The results keep Python TTP's dict key order, so jinja2, csv, tabulate and
  table cells, ``str()`` of the results, syslog messages, ``deepdiff``,
  ``dict_to_list`` and macros see a dict's keys in TTP's order, where they
  were sorted (`#414 <https://github.com/roc-ops/gottp/issues/414>`_).
* ``to_ip`` and ``to_net`` return ``ipaddress`` objects, so ``network``,
  ``version``, ``is_private`` and the other attributes work after them, and
  ``cidr_match`` checks IPv4 and IPv6 networks and raises on a bad prefix
  (`#324 <https://github.com/roc-ops/gottp/issues/324>`_,
  `#325 <https://github.com/roc-ops/gottp/issues/325>`_).
* Match functions handle values and arguments that aren't strings as Python
  does, raising where TTP raises
  (`#326 <https://github.com/roc-ops/gottp/issues/326>`_), and only TTP's
  ``get_arg_from_vars`` functions read a string argument as a template
  variable (`#327 <https://github.com/roc-ops/gottp/issues/327>`_).
* ``rlookup`` and ``gpvlookup`` are TTP's
  (`#328 <https://github.com/roc-ops/gottp/issues/328>`_), and
  ``lookup(template=...)`` and ``lookup(group=...)`` read parse results
  (`#306 <https://github.com/roc-ops/gottp/issues/306>`_).
* A ``set()`` on a line without text needs a positional value
  (`#329 <https://github.com/roc-ops/gottp/issues/329>`_), and on a line of
  text the functions after ``set()`` run on its value
  (`#380 <https://github.com/roc-ops/gottp/issues/380>`_).
* Arguments that are Python expressions are evaluated
  (`#272 <https://github.com/roc-ops/gottp/issues/272>`_), and ``sformat``
  is Python's ``str.format``
  (`#316 <https://github.com/roc-ops/gottp/issues/316>`_).
* Starlark macros print, measure and compare as Python does (``str()``,
  ``len()``, ``type()``, ``bool`` as ``int``), and more Python syntax runs
  (``is``, ``**``, set literals, chained comparisons, ``del``, a loop's
  ``else``, ``:=``) (`#332 <https://github.com/roc-ops/gottp/issues/332>`_,
  `#364 <https://github.com/roc-ops/gottp/issues/364>`_,
  `#377 <https://github.com/roc-ops/gottp/issues/377>`_,
  `#407 <https://github.com/roc-ops/gottp/issues/407>`_,
  `#416 <https://github.com/roc-ops/gottp/issues/416>`_).
* ``ini`` data is read by configparser's rules
  (`#307 <https://github.com/roc-ops/gottp/issues/307>`_).
* ``format="n2g"`` draws yEd diagrams and output ``validate_yangson`` runs,
  where both failed (`#277 <https://github.com/roc-ops/gottp/issues/277>`_,
  `#276 <https://github.com/roc-ops/gottp/issues/276>`_).

Changed in v0.2.0 to match TTP
------------------------------

Earlier gottp versions differed from TTP here. v0.2.0 behaves as TTP does,
which can change the results of existing templates. The
`migration guide <https://github.com/roc-ops/gottp/blob/main/docs/MIGRATION_GUIDE.md#upgrading-from-v0114-to-v020>`__
has the details:

* A template with child ``<template>`` tags gives one result per child
  (`#77 <https://github.com/roc-ops/gottp/issues/77>`_).
* A formatter's text is the template's result, the ``tabulate``, ``yaml``
  and ``pprint`` formatters write Python's text, and the ``file`` and
  ``syslog`` returners write and send
  (`#98 <https://github.com/roc-ops/gottp/issues/98>`_,
  `#254 <https://github.com/roc-ops/gottp/issues/254>`_).
* Match and group functions bind their arguments and raise as their Python
  definitions do (`#261 <https://github.com/roc-ops/gottp/issues/261>`_,
  `#317 <https://github.com/roc-ops/gottp/issues/317>`_).
* A line of text and ``set()`` variables matches only its text
  (`#291 <https://github.com/roc-ops/gottp/issues/291>`_).
* Cerberus validation is Cerberus 1.3.8's, and group ``validate`` adds TTP's
  fields (`#259 <https://github.com/roc-ops/gottp/issues/259>`_).
* ``<input url>``, a group's ``input=`` path, ``include=`` and ``<extend>``
  read files as TTP does
  (`#246 <https://github.com/roc-ops/gottp/issues/246>`_,
  `#96 <https://github.com/roc-ops/gottp/issues/96>`_,
  `#93 <https://github.com/roc-ops/gottp/issues/93>`_).
* ``PythonParser`` routes inputs and adds up results as ``ttp()`` does
  (`#198 <https://github.com/roc-ops/gottp/issues/198>`_).

Changed in v0.1.14 to match TTP
-------------------------------

Earlier gottp versions differed here. They now behave as TTP does, which can
change results of existing templates:

* Captures keep trailing whitespace: ``{{ x | re(".*") }}`` on ``a 1  ``
  gives ``"1  "`` (`#33 <https://github.com/roc-ops/gottp/issues/33>`_).
* An indented template line matches only the same indent: two spaces match
  exactly two spaces, a tab only a tab
  (`#30 <https://github.com/roc-ops/gottp/issues/30>`_).
* Blank data lines are matched like other lines
  (`#162 <https://github.com/roc-ops/gottp/issues/162>`_).
* Regexes are Python's: ``\d``, ``\s`` and ``\w`` are Unicode
  (`#151 <https://github.com/roc-ops/gottp/issues/151>`_).
* ``upper``, ``lower``, ``strip``, ``split``, ``replace``, ``startswith`` and
  ``endswith`` are Python's ``str`` methods: ``split()`` splits on whitespace.
* A group macro's in-place changes to ``data`` are kept, and its return value
  is handled as in TTP (`#97 <https://github.com/roc-ops/gottp/issues/97>`_).
* Text outside any ``<group>`` is parsed only in a template without tags.
* The ``_headers_`` indicator is new
  (`#68 <https://github.com/roc-ops/gottp/issues/68>`_).
* ``Parse`` no longer validates YANG; only ``ParseWithValidation`` does
  (`#58 <https://github.com/roc-ops/gottp/issues/58>`_).

See the CHANGELOG for the full list.

Porting templates
-----------------

See the
`migration guide <https://github.com/roc-ops/gottp/blob/main/docs/MIGRATION_GUIDE.md>`_
for API changes, and :doc:`Performance` for benchmarks.
