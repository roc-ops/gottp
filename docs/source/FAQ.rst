FAQ
===

General
-------

**Q: Is GoTTP compatible with Python TTP templates?**

A: GoTTP reads TTP templates and aims to give the results Python TTP 0.10.1
gives. Most templates work unchanged. The known differences are summarised in
:doc:`Differences from Python TTP`. After compiling a template, check
``GetWarnings()``: gottp warns about most constructs it reads differently.

**Q: What does GoTTP add?**

A: Compiled templates that are immutable and safe for concurrent use, saved
templates (gob, JSON or YAML bytes), compile warnings, YANG validation, source
maps, streaming, and custom functions written in Go.

**Q: How do I migrate from Python TTP?**

A: See the
`migration guide <https://github.com/roc-ops/gottp/blob/main/docs/MIGRATION_GUIDE.md>`_.
The template usually stays the same; the calling code changes. Note that
``Parse`` returns one result per input, where TTP's ``result()`` wraps that list
once more per template.

**Q: Is there a command-line tool?**

A: Not a port of TTP's ``ttp`` command. The ``gottp`` command (new in v0.4.0)
keeps and checks a parser library: samples, approved outputs, schemas, the
sample guard and an MCP server. Install it with
``go install github.com/roc-ops/gottp/cmd/gottp@v0.4.0``, or download a
release binary, and see
`Parser libraries <https://github.com/roc-ops/gottp/blob/main/docs/PARSER_LIBRARY.md>`__.

Upgrading to v0.4.0
-------------------

The `migration guide
<https://github.com/roc-ops/gottp/blob/main/docs/MIGRATION_GUIDE.md#upgrading-from-v030-to-v040>`__
has a checklist of the changes most likely to affect you.

**Q: A variable named** ``default`` **now gives** ``"None"`` **, or one named** ``chain`` **no longer compiles.**

A: A match variable named after a TTP function runs that function, as in
Python TTP 0.10.1 (`#779 <https://github.com/roc-ops/gottp/issues/779>`_): ``{{ default }}`` fills ``"None"`` where its
line didn't match, and ``{{ chain }}`` fails the compile. The compile warns
for each such variable. Rename it to keep a plain value.

**Q: A template that compiled now fails with "captured twice" or "attribute ... twice".**

A: A line that captures one variable twice (`#781 <https://github.com/roc-ops/gottp/issues/781>`_) and a tag with the same
attribute written twice (`#782 <https://github.com/roc-ops/gottp/issues/782>`_) fail in Python TTP, and now in gottp.

**Q: An empty input gives** ``[]`` **, not** ``[{}]`` **.**

A: A 0-byte input is no input, as in TTP (`#470 <https://github.com/roc-ops/gottp/issues/470>`_).

**Q: A** ``yang=`` **group that was valid now has errors or warnings.**

A: Validation now checks the output as saved, ``must`` statements and
leafrefs, and reports a ``when`` or ``must`` it can't decide as a warning
(`#652 <https://github.com/roc-ops/gottp/issues/652>`_, `#635 <https://github.com/roc-ops/gottp/issues/635>`_, `#734 <https://github.com/roc-ops/gottp/issues/734>`_). See :doc:`YANG Validation`.

Upgrading to v0.3.0
-------------------

The `migration guide
<https://github.com/roc-ops/gottp/blob/main/docs/MIGRATION_GUIDE.md#upgrading-from-v020-to-v030>`__
has a checklist of the changes most likely to affect you.

**Q: The text of my jinja2, csv or tabulate output, or of** ``returner="terminal"`` **, lists keys in another order.**

A: A dict's keys now come in the order Python TTP's results add them, where
gottp sorted them (`#414 <https://github.com/roc-ops/gottp/issues/414>`_).
The ``json``, ``yaml`` and ``pprint`` formatters still sort keys, as TTP's
do. A Go caller reads the order with ``ParseOptions.KeyOrder`` or
``ParseResult.KeyOrder``.

**Q: A function after** ``to_ip`` **,** ``to_int`` **or** ``to_list`` **now fails the parse.**

A: ``to_ip`` and ``to_net`` return ``ipaddress`` objects, and a function
written for text raises on an object, an int or a list, as in TTP
(`#324 <https://github.com/roc-ops/gottp/issues/324>`_,
`#326 <https://github.com/roc-ops/gottp/issues/326>`_). Put the text
functions first, or convert back with ``to_str``.

**Q: An argument such as** ``set(1+2)`` **now gives** ``3`` **, or fails the compile.**

A: Arguments that are Python expressions are evaluated, as TTP evaluates
them (`#272 <https://github.com/roc-ops/gottp/issues/272>`_). An expression
gottp doesn't evaluate (a lambda, a comprehension) fails the compile. Quote
the argument to pass its text.

**Q: A macro block that was skipped now runs.**

A: Blocks with ``is``, ``**``, set literals, chained comparisons, ``del``, a
loop's ``else`` or ``:=`` now load
(`#364 <https://github.com/roc-ops/gottp/issues/364>`_,
`#377 <https://github.com/roc-ops/gottp/issues/377>`_,
`#407 <https://github.com/roc-ops/gottp/issues/407>`_), so their macros
change the results where the block was skipped with a warning before.

**Q: A long parse with** ``Sandbox`` **now fails.**

A: A ``Sandbox`` parse stops after 30 seconds. Set
``MacroLimits.ParseTimeout`` for longer parses, and pass
``ParseOptions.Context`` to cancel one yourself. See
:doc:`Macro Tag/Macro Tag`.

Upgrading to v0.2.0
-------------------

The `migration guide
<https://github.com/roc-ops/gottp/blob/main/docs/MIGRATION_GUIDE.md#upgrading-from-v0114-to-v020>`__
has a checklist of the changes most likely to affect you.

**Q: My template with child templates returns a different shape.**

A: A template with child ``<template>`` tags gives one result per child, as
Python TTP's ``result()`` does
(`#77 <https://github.com/roc-ops/gottp/issues/77>`_). Use
``ParseOptions.Structure`` (``"list"`` or ``"dictionary"``) for a shape that
doesn't depend on the template, and ``HasChildTemplates()`` to find the
templates it affects.

**Q: A template that worked now fails the parse with a Python error.**

A: Match and group functions raise where TTP raises: ``to_float`` and
``to_ip`` on text they can't read, ``join`` on a list of ints, ``greaterthan``
after ``to_int``, ``{{ v | ignore }}``, and a call with an argument the
function doesn't take. The error names TTP's exception. See
:doc:`Match Variables/Functions` and :doc:`Groups/Functions`.

**Q: My output now returns text instead of a list, or writes a file.**

A: A formatter's text is the template's result, as in TTP, and
``returner="file"`` and ``returner="syslog"`` now write files and send
messages. See :doc:`Outputs/index`.

**Q: ``_validation_valid_`` is gone from my records.**

A: Group ``validate`` adds TTP's fields: ``valid`` (or the ``result=`` name),
and the ``errors=`` field with Cerberus's errors dict
(`#259 <https://github.com/roc-ops/gottp/issues/259>`_).

Upgrading to v0.1.14
--------------------

**Q: My captured values now end with spaces.**

A: A greedy capture keeps trailing whitespace, as in TTP
(`#33 <https://github.com/roc-ops/gottp/issues/33>`_):
``{{ x | re(".*") }}`` on ``name foo bar  `` gives ``"foo bar  "``. Add
``| strip`` (or ``| rstrip``) to remove it.

**Q: An indented template line no longer matches.**

A: Indented template lines now match only the same indent, as in TTP
(`#30 <https://github.com/roc-ops/gottp/issues/30>`_). A template line indented
with two spaces matches data indented with exactly two spaces; a tab matches
only a tab. Make the template's indent match the data.

**Q: A pattern now matches blank lines.**

A: Blank data lines are matched like other lines, as in TTP
(`#162 <https://github.com/roc-ops/gottp/issues/162>`_), so ``re(".*")`` and
``_line_`` can match them.

**Q: Parse no longer reports YANG errors.**

A: Only ``ParseWithValidation`` validates YANG
(`#58 <https://github.com/roc-ops/gottp/issues/58>`_). See
:doc:`YANG Validation`.

**Q: ``split``, ``strip`` or ``upper`` behave differently.**

A: They are Python's ``str`` methods now, as in TTP: ``split()`` without an
argument splits on runs of whitespace, and ``strip(chars)`` strips those
characters.

The CHANGELOG lists every change.

Templates
---------

**Q: Can I use Python code in macros?**

A: Yes, as Starlark. A ``<macro>`` without a ``language`` attribute runs as
Starlark, which has Python's syntax for most code. gottp adds Python built-ins
Starlark lacks and rewrites most Python-only syntax (``is``, ``**``, set
literals, chained comparisons, ``del``, a loop's ``else``, ``:=``).
f-strings, ``import``, ``try``, ``with``, ``class``, ``global`` and
``nonlocal`` still fail to compile
(`#228 <https://github.com/roc-ops/gottp/issues/228>`_). gottp doesn't run
CPython: a ``<macro language="python">`` compiles with a warning, and a parse
that calls one of its macros fails
(`#104 <https://github.com/roc-ops/gottp/issues/104>`_).

**Q: Can a macro read template variables through ``_ttp_``?**

A: Yes. ``_ttp_["vars"]`` and ``_ttp_["global_vars"]`` hold the parse's
variables, read-only. TTP's functions and Python objects in ``_ttp_``
(``_ttp_["match"]``, ``_ttp_["parser_object"]``) are not available
(`#206 <https://github.com/roc-ops/gottp/issues/206>`_). See
:doc:`Macro Tag/Macro Tag`.

**Q: Are all TTP functions available?**

A: Most are. ``geoip_lookup`` is not supported: the compile warns and a
parse that runs it fails
(`#698 <https://github.com/roc-ops/gottp/issues/698>`_). ``to_ip`` and ``to_net`` return ``ipaddress`` objects whose
attributes later functions read, as in TTP, and the variable keeps the
object's text once its functions are done
(`#324 <https://github.com/roc-ops/gottp/issues/324>`_). Group
``str_to_unicode`` is not available: it is skipped, with a warning at
compile time.

**Q: Where are my template's problems reported?**

A: Broken syntax is a compile error from ``CompileTemplate``. Problems gottp
can work around are in ``GetWarnings()``. ``ValidateTemplateWithOptions``
gives both without parsing anything.

Performance
-----------

**Q: Is GoTTP faster than Python TTP?**

A: Yes, in the benchmarks on the :doc:`Performance` page. Those numbers are
dated; measure your own templates.

**Q: Can I use GoTTP concurrently?**

A: Yes. Use one ``CompiledTemplate`` from many goroutines.

**Q: How do I parse large inputs?**

A: Compile once and reuse the template. For very large inputs, ``ParseStream``
returns records one at a time instead of building the whole result.

Inputs and outputs
------------------

**Q: What input loaders are supported?**

A: Inline ``<input load="text">`` data, data passed to ``Parse``, and the
files an ``<input url=...>`` or a group's ``input=`` names (a file, or the
files in a directory). ``<vars>`` and
``<lookup>`` read ``python``, ``yaml``, ``json``, ``csv`` and ``ini`` text. See
:doc:`Inputs/index`.

**Q: What output formatters are supported?**

A: ``raw``, ``json``, ``yaml``, ``pprint``, ``csv``, ``table``,
``tabulate``, ``jinja2`` (a subset of Jinja2) and ``excel`` (with
``returner="file"``, no Python or openpyxl needed; see the next question).
``n2g`` draws yEd diagrams; its draw.io module, layouts and SVG nodes aren't ported
and fail the parse (`#277 <https://github.com/roc-ops/gottp/issues/277>`_). See
:doc:`Outputs/Formatters`.

**Q: Why does my template with format="excel" fail to compile?**

A: The ``excel`` formatter isn't built into the library, so programs that
don't use it don't link excelize and its dependencies. Import its package
once, anywhere in the program, for its side effect:

.. code-block:: go

   import _ "github.com/roc-ops/gottp/excel"

Without it, a template with ``format="excel"`` fails to compile with an
error that says so, as Python TTP's excel formatter needs openpyxl
installed. The browser editor imports it.

**Q: What returners are supported?**

A: All of TTP's: ``self`` (the default), ``terminal``, ``file`` and
``syslog``. As in TTP, ``file`` and ``syslog`` write files and send UDP
messages whenever a template that uses them is parsed, from the Go library
too, so check templates from elsewhere before you parse with them, or
compile them with ``CompileOptions{Sandbox: true}``, which refuses these
returners and every other side effect a template can cause. In the
browser editor (js/wasm) they do nothing. An output whose returners don't
include ``self`` returns its data unchanged. See :doc:`Outputs/Returners`.

Macros
------

**Q: What macro languages are supported?**

A: Starlark (the default) and JavaScript (``language="js"``). gottp doesn't
run ``language="python"`` macros: leave the attribute off, and the macro runs
as Starlark, which has Python's built-ins.

**Q: How do I set the macro language?**

A: Use the ``language`` attribute. Leave it out for Starlark:

.. code-block:: xml

   <macro>
   def process_data(data):
       return data.upper()
   </macro>

Troubleshooting
---------------

**Q: My results are empty.**

A: Check that:

1. each template line matches its data line exactly, including the indent;
2. the ``Inputs`` are passed as ``{name: text}``, and with ``NewParser()``,
   ``AddInput(data, name)`` gets the data first;
3. no group function or ``contains=`` filter drops every record;
4. ``GetWarnings()`` reports nothing unexpected.

**Q: A macro fails.**

A: Check the error and the compile warnings: a macro block that doesn't
compile is skipped with a warning. Python-only syntax that Starlark lacks is
the usual cause.
