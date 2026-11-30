Formatters
==========

GoTTP supports a number of output formatters.

.. list-table:: Formatters
   :widths: 20 80
   :header-rows: 1

   * - Name
     - Description
   * - ``raw`` ✅
     - Default formatter, results returned as-is (native Go structure)
   * - ``yaml`` ✅
     - Results transformed into YAML structured, multi-line text
   * - ``json`` ✅
     - Results transformed into JSON structured, multi-line text
   * - ``csv`` ✅
     - Results transformed into CSV spreadsheet format
   * - ``table`` ✅
     - Results transformed into a list of lists, each list representing table row
   * - ``pprint`` ✅
     - Results formatted as Python's ``pprint.pformat(data, indent=4)``
   * - ``tabulate`` ✅
     - Results formatted as a plain-text table with aligned columns
   * - ``excel`` ✅
     - Excel workbook (.xlsx), saved by ``returner="file"``
   * - ``jinja2`` ✅
     - Results rendered with a Jinja2 template from the output tag's text. gottp renders a subset of Jinja2 and fails on the rest (see below)
   * - ``n2g`` ✅
     - yEd GraphML diagram, as N2G draws it. The draw.io module and layouts aren't ported (see below)

raw
---

If format is raw, no formatting will be applied and native Go structure will be returned, results will not be converted to string.

**Example:**

.. code-block:: xml

   <output format="raw" returner="self"/>

yaml
----

This formatter will run results through YAML encoder to produce YAML structured results.

The text is what Python TTP's formatter writes, PyYAML's ``yaml.dump(data, default_flow_style=False)`` (#263):

* keys sorted, block style with two spaces of indent, a list in a dict not indented under its key, and ``[]`` and ``{}`` for an empty list and dict;
* a string plain where YAML 1.1 reads it back as a string; otherwise single-quoted (``'yes'``, ``'no'``, ``'null'``, ``'~'``, ``'007'``, ``'1.5'``, ``'2024-01-01'``, ``'a: b'``, ``'a #b'``, ``'- x'``, ``''``, and a string with leading or trailing spaces);
* double-quoted with escapes where single quotes can't hold it: a non-ASCII character (``"caf\xE9"``, ``"\u65E5"``), a tab or control character, and spaces next to a line break; a multi-line string is single- or double-quoted, never a ``|`` block;
* a long string folded at a space past column 80, and a key of 123 characters or more, an empty key or a multi-line key written as ``? key``;
* ``null``, ``true`` and ``false``; a float as Python's repr, lower-cased (``1.0e+17``, ``.nan``, ``.inf``, ``-.inf``);
* ``...`` after a lone plain value at the top (a value from another formatter, ``yaml.dump("text")``).

A dict or list the results hold twice is written in full the first time,
with an anchor, and as an alias after that (``&id001``, ``*id001``), as
PyYAML writes an object it meets twice. gottp's results share a dict where
TTP's do: the records of one parse that find one lookup entry, or that hold
one template variable's dict, hold one copy of it, so a lookup's result
added to several records is written once (#293):

.. code-block:: yaml

   - interfaces:
     - info: &id001
         site: x
       name: Gi1
     - info: *id001
       name: Gi2


**Example:**

.. code-block:: xml

   <output format="yaml" returner="terminal"/>

pprint
------

This formatter writes the results as Python's ``pprint.pformat(data, indent=4)`` does, which is Python TTP's formatter (#279):

* a value that fits in what is left of the 80-column line is written as Python's ``repr()`` of it; a dict or list that doesn't fit is written an item to a line, each item indented under the first, with three spaces after the opening ``{`` or ``[``;
* dict keys sorted;
* a string that doesn't fit is split into adjacent literals at its line breaks and after runs of whitespace, in parentheses at the top level;
* strings quoted and escaped as ``repr()`` does: in single quotes, or double quotes for a string with ``'`` and no ``"``, with ``\n``, ``\t``, ``\x00`` and the like for characters that aren't printable; floats as Python writes them (``1.0``, ``1e+16``, ``nan``).

**Example:**

.. code-block:: xml

   <output format="pprint" returner="terminal"/>

json
----

This formatter will run results through JSON encoder to produce JSON structured results.

The text is what Python TTP's formatter writes, ``json.dumps(data, sort_keys=True, indent=4, separators=(",", ": "))`` (#200, #208):

* keys sorted, four spaces of indent per level, ``[]`` and ``{}`` for an empty list and dict;
* ``&``, ``<``, ``>`` and ``/`` as they are, and every character after ``~`` (U+007E) as a ``\uXXXX`` escape, a surrogate pair above U+FFFF (``é`` is ``\u00e9``), as ``json.dumps`` does by default;
* a float as Python writes it: ``3.0``, ``2.5``, ``1e+16``, ``1e-05``, and ``NaN``, ``Infinity`` and ``-Infinity`` for nan and inf (not valid JSON, as in Python).

A whole number read from a JSON ``<lookup>``, ``<vars load="json">`` or JSON input stays an int (``5``), as Python's ``json.loads`` keeps it. So does a lookup table loaded with the Go functions ``LoadLookupFromJSON`` or ``LoadLookupsFromJSON``, and the editor's lookups and vars panes. An integer too large for int64 keeps every digit. A float64 that a Go caller puts in ``ParseOptions.Lookups`` or the vars (for example from ``json.Unmarshal``) is a float, so a whole one is written ``5.0``.

Where gottp's text can differ from TTP's: a macro that returns a dict with int keys gets them written as their digits but sorted as strings (``"10"``, ``"100"``, ``"9"``), where Python sorts them as numbers (``"9"``, ``"10"``, ``"100"``), since a Go map key is a string. Other non-string keys are written as Python writes them: ``"true"``, ``"false"``, ``"null"`` and a float's repr.

This is the ``<output format="json">`` formatter only. ``Parse`` results
marshalled with Go's ``encoding/json`` are Go's text, not TTP's (``3`` for a
whole float, ``\u003c`` for ``<``, and so on).

**Example:**

.. code-block:: xml

   <output format="json" returner="terminal"/>

csv
---

Uses table formatter results to emit CSV spreadsheet format.

**Example:**

.. code-block:: xml

   <output format="csv" returner="file" url="/path/to/output" filename="results.csv"/>

table
-----

Results transformed into a list of lists, each list representing table row. Used by CSV formatter.

With ``key``, a dict of dicts (``<group name="vlans.{{ vid }}">`` with
``path="vlans" key="vid"``) gives a row for each of its values, in the dict's
order, with its key in the ``key`` column. As in TTP (its ``dict_to_list``),
the key is added to the results' dicts themselves (a key they have keeps its
place and takes the dict's key as its value, a new one goes last), so the
outputs after this one, and the results, see it. The csv, tabulate and excel
formatters do the same.

**Example:**

.. code-block:: xml

   <output format="table" returner="terminal"/>

tabulate
--------

Uses the table formatter's rows to draw a plain-text table, as TTP does with
the `tabulate <https://pypi.org/project/tabulate/>`_ module: gottp has a Go
port of python-tabulate 0.9.0, so the text is the same except where
KNOWN_DIFFERENCES says otherwise (``"\x01"`` rows and wide characters). The
first row is the headers. Number columns (``1``, ``-2.5``, ``1.50``, ``1e3``)
are aligned on the decimal point, other columns to the left, a column is
usually two wider than its header (``pretty`` adds no padding), trailing spaces are stripped and the text
has no final newline. A float column prints with ``floatfmt`` (``g`` by
default, so ``1.50`` prints as ``1.5``). A cell that holds a dict or a list
prints as Python's ``str()`` of it (``{'ip': '1.1.1.1'}``), its strings
quoted and escaped as Python's ``repr()`` writes them, and its keys in the
order TTP's results added them (#414). Widths count
characters, as tabulate does without the optional ``wcwidth`` module, so a
wide East Asian character counts as one column.

``format_attributes`` holds tabulate's keyword arguments, read as TTP reads
them (a bare word is its own text, so ``tablefmt=grid`` works):

* ``tablefmt`` - table format: ``plain``, ``simple`` (the default), ``grid``,
  ``simple_grid``, ``rounded_grid``, ``heavy_grid``, ``mixed_grid``,
  ``double_grid``, ``fancy_grid``, ``outline``, ``simple_outline``,
  ``rounded_outline``, ``heavy_outline``, ``mixed_outline``,
  ``double_outline``, ``fancy_outline``, ``github``, ``pipe``, ``orgtbl``,
  ``jira``, ``presto``, ``pretty``, ``psql``, ``rst``, ``mediawiki``,
  ``moinmoin``, ``youtrack``, ``html``, ``unsafehtml``, ``latex``,
  ``latex_raw``, ``latex_booktabs``, ``latex_longtable``, ``textile``,
  ``asciidoc`` and ``tsv``; an unknown name draws ``simple``;
* ``floatfmt`` and ``intfmt`` - Python format specs (``'.2f'``, ``','``),
  one for every column or a list with one per column;
* ``numalign`` and ``stralign`` - ``right``, ``center``, ``decimal``,
  ``left`` or ``None``;
* ``colalign`` - a list of alignments, one per column;
* ``missingval`` - the text for a ``None`` value (a missing cell is the
  table formatter's ``missing``, ``""`` by default);
* ``showindex`` - ``True`` or ``"always"`` adds a row-number column, a list
  gives its values;
* ``disable_numparse`` - ``True``, or a list of column numbers, to treat
  numbers as text;
* ``rowalign`` - vertical alignment of cells with line breaks.

* ``maxcolwidths`` - wrap each cell's text to a width: one number for every
  column, or a list with one per column (``None`` doesn't wrap that column).
  Numbers aren't wrapped. The text is split at spaces and after hyphens and
  a word longer than the width is broken, as tabulate does with Python's
  ``textwrap`` (`#270 <https://github.com/roc-ops/gottp/issues/270>`_);
* ``maxheadercolwidths`` - the same for the headers.

An argument tabulate rejects (an unknown keyword, a positional argument,
``headers``) fails the parse, as in TTP.

**Example:**

.. code-block:: xml

   <output path="bgp_config.peers" format="tabulate"
           format_attributes="tablefmt='fancy_grid'"/>

gives:

.. code-block:: text

   ╒═══════════════╤═══════════════╕
   │ description   │ peer          │
   ╞═══════════════╪═══════════════╡
   │ vic-mel-core1 │ 10.145.1.9    │
   ├───────────────┼───────────────┤
   │ qld-bri-core1 │ 192.168.101.1 │
   ╘═══════════════╧═══════════════╛

excel
-----

Results formatted as an Excel workbook, as TTP's excel formatter (which uses openpyxl) formats them, with one sheet per item of the ``table`` setting. Each sheet's rows are made as the table formatter makes them. ``returner="file"`` saves the workbook as ``url/filename``, adding ``.xlsx`` when the filename doesn't end with it. gottp writes the workbook with `excelize <https://github.com/xuri/excelize>`_, so no Python or openpyxl is needed.

The formatter is opt-in: so that programs that don't use it don't link excelize and its dependencies, it isn't built into the library. Enable it by importing its package once, anywhere in the program:

.. code-block:: go

   import _ "github.com/roc-ops/gottp/excel"

Without that import, a template with ``format="excel"`` fails to compile with an error that says so, as Python TTP's excel formatter needs openpyxl installed. The browser editor imports it.

**Settings:**

* ``table`` - required, in the tag's body: a list of dicts, one per sheet. Each takes:

  * ``path`` - dot-separated path to the sheet's results. Required in practice: as in TTP, a sheet without a path looks up the key ``""``, which fails the parse.
  * ``headers`` - comma-separated headers, or a list; default every row's keys, sorted
  * ``missing`` - value for a cell a row has no key for, default empty
  * ``key`` - key name to turn a dictionary into rows, as the table formatter's ``key``
  * ``strict`` - default true; with false a path that isn't in the results gives an empty sheet instead of failing
  * ``tab_name`` - the sheet's name, a string, default ``Sheet<index>`` counting from 0 (``Sheet0``, ``Sheet1``). A name a sheet already has (compared without case) gets a number added, as openpyxl adds it (``ifs1``). A name openpyxl takes as false (``""``, ``None``) is openpyxl's default, ``Sheet``; any other value that isn't a string fails the parse, as openpyxl raises ``TypeError``.

* ``filename`` - required; the workbook's name.
* ``url`` - the folder, default ``./Output/``.
* ``update`` - with a true value and an existing ``url/filename`` workbook (an absolute ``filename`` is the path, as Python's ``os.path.join`` makes it), that workbook is loaded: a sheet it already has gets the new rows added after its own, without the headers, and other sheets are added. A sheet's rows are counted as openpyxl counts them, up to its last row with a cell, even an empty one, so the rows go after a row of empty values. As in TTP, any attribute text is true; ``update="False"`` updates too.

Cells hold what openpyxl writes: strings (cut to 32767 characters; one starting with ``=`` is a formula), numbers, ``True`` and ``False``. A ``None`` value leaves the cell out and an empty string writes an empty cell, as openpyxl writes them (so a row of empty strings counts as a row for ``update``; a row of ``None`` values doesn't). A list or dict value fails the parse (openpyxl's ``Cannot convert ... to Excel``), as does a character openpyxl rejects. The headers aren't styled.

With ``returner="self"`` the result is the workbook, whose JSON form lists each sheet's name and the rows the output added (``{"sheets": [{"name": "interfaces", "rows": [["interface", "ip"], ...]}]}``); Python TTP's is an openpyxl ``Workbook`` object.

**Example:**

.. code-block:: xml

   <output format="excel" returner="file" url="./Output/" filename="results_%Y-%m-%d.xlsx" load="yaml">
   table:
     - path: interfaces
       headers: interface, ip, mask, vrf, description
       tab_name: interfaces
     - path: bgp_peers
       tab_name: bgp_peers
   </output>

jinja2
------

Results rendered with a Jinja2 template, written in the output tag's text.
Within the template, the whole results are in the ``_data_`` variable: with
the default ``per_input`` results, a list with one item per input. For a
group-specific output (``<group output="name">``), ``_data_`` is that group's
results. The output's value is the rendered text.

As in Python TTP, the environment has ``trim_blocks`` and ``lstrip_blocks``
on, so a block tag alone on its line leaves no blank line, and one trailing
newline of the template is dropped.

**Example:**

.. code-block:: xml

   <group name="interfaces*">
   interface {{ interface }}
    ip address {{ ip }} {{ mask }}
   </group>

   <output format="jinja2">
   {% for result in _data_ %}
   {% for i in result.interfaces %}
   interface {{ i.interface | upper }}
     ip address {{ i.ip }} {{ i.mask | default('255.255.255.255') }}
   {% endfor %}
   {% endfor %}
   </output>

gottp doesn't use Python's Jinja2. It has its own renderer for the parts of
Jinja2 3.1 that templates of results use. A template that uses anything else
fails to compile (or, for a Python method or value it finds only at run
time, fails the parse).

It is tested against Jinja2 3.1.6 (``internal/jinja2/testdata``, from
``gen_cases.py``). There are 817 templates: the tags, loops, whitespace
control, literals and number syntax, methods, ``%`` formatting, slices,
``tojson``, ``{% filter %}`` blocks, and the errors (``{% set loop %}`` in a
loop, ``{% set true = 1 %}``, ``{{ 01 }}``, ...). gottp must match each one
byte for byte, or raise the same kind of error. There is also a matrix of
29,525 cases:

* every filter below, with a few argument sets each, and every test, on 51
  values (undefined, ``None``, booleans, ints, a big int, floats, strings,
  lists, tuples, dicts, ranges, a generator and dict views);
* 15 operators on each pair of 21 operands (but ``**`` to a large power);
* 10 slices of each of the 51 values, inside ``{{ }}``, in a ``set``, in a
  test and as a loop's sequence;
* ``tojson`` results with each operator and operand, each ``str`` method,
  each filter and each test;
* a ``{% filter %}`` block and a block ``set`` with each filter;
* assignments to ``loop``, ``self``, the constants and the globals;
* where Jinja2's compiler folds constants (below), slice steps, range
  slices with big ints, generators, and ints past 4300 digits.

A third set, ``fuzz.json`` (from ``gen_fuzz.py``, with a fixed seed), has
7,000 random templates: expressions, tags, filters, tests, slices,
literals, dict building, ``tojson``'s result, number literals and folded
constants. For each matrix and fuzz case, gottp gives Jinja2's text, fails
where Jinja2 raises, or fails as unsupported. With ``GOTTP_PYTHON`` pointing at a Python
with Jinja2 3.1.6, the tests also render a fresh set of random templates
with it (``GOTTP_JINJA2_FUZZ_SEED`` picks the seed).

As in Jinja2, an expression of constants is computed when the template
compiles, where Jinja2's compiler computes it: a ``{{ }}``, and the
operators, filters, tests, subscripts and calls under a tag (a literal
list or dict directly in a ``{% set %}`` isn't computed itself). A
constant that Jinja2 writes into its code as ``inf`` or ``nan`` (``{% set
q = 'inf'|float %}{{ q }}``, ``{{ [1e1000, i] }}``) raises NameError when it
runs, as in Jinja2, and an int of more than 4300 digits fails to print or
to compile (ValueError), as in Python 3.12 (``{{ 10**5000 }}``).

The filters that return a generator (``map``, ``select``, ``reject``,
``selectattr``, ``rejectattr``, ``unique``, ``items``) and ``reverse`` give
one that runs as it is read and can be read once, as in Python:
``{% set g = l|select %}{{ g|first }}{{ g|list }}`` lists the items after
the first, and ``(1)|map('upper')`` fails only when it is read. A block
``{% set x | f(v) %}`` fails to compile where ``v`` isn't used in its body
or the tags around it, as in Jinja2 3.1.6 (AssertionError).

Where Jinja2 renders, gottp also fails in a few places outside the subset:

* printing a generator (``map`` and the other filters that return one,
  without ``list``) or a dict view, and a set operation on a dict view;
* reading a generator inside a ``{% for %}`` loop over it (gottp reads the
  loop's items first);
* a string or list over 2**26 items (MemoryError, such as
  ``'x' * 10**12``), and a range whose start, stop or step is past 2**60;
* a dict key that isn't a string (``{{ {(1)[1:]: 1} }}`` prints
  ``{Undefined: 1}`` in Jinja2);
* a Python attribute that starts with ``__`` (``{{ x.__class__ }}``);
* ``sameas`` with a value other than ``none``, ``true`` or ``false``;
* ``str.format`` with an int of more than 4300 digits;
* a constant expression Jinja2 computes when it compiles, where gottp
  can't compute it (one of the above, in constants);
* assigning (``set``, a loop variable) a variable the template is
  rendered with, such as ``{% set _data_ = ... %}``;
* the uses of ``tojson``'s result listed below, and the global ``self``.

As in Jinja2, a ``{% for %}`` loop's body and its ``{% else %}`` body are
each their own scope: a ``set`` inside them is gone after the loop.

A dict of the results walks its keys in the order TTP's results added
them (below).

Supported:

* ``{{ ... }}``, ``{# ... #}``, ``{% raw %}``, and whitespace control with
  ``-`` and ``+`` on any tag.
* ``{% if %}`` / ``{% elif %}`` / ``{% else %}``; ``{% for %}`` with tuple
  unpacking, an ``if`` filter, ``{% else %}`` and ``loop`` (``index``,
  ``index0``, ``revindex``, ``revindex0``, ``first``, ``last``, ``length``,
  ``previtem``, ``nextitem``, ``depth``, ``depth0``, ``cycle()``);
  ``{% set %}``, including block ``{% set %}`` and ``namespace()``
  attributes; ``{% filter %}``. A ``{% filter %}`` or block ``{% set %}``
  body is a scope of its own: a ``set`` inside it isn't seen after it. The
  filters of a ``{% filter %}`` block must return a string, as in Jinja2,
  which raises TypeError for ``{% filter list %}``, ``{% filter length %}``,
  ``{% filter int %}`` or ``{% filter first %}`` on an empty block.
* Expressions: literals (strings, numbers, lists, tuples, dicts with string
  keys), attribute and item lookup (a Python attribute first, as in Jinja2),
  slices, ``and``/``or``/``not``, comparisons, ``in``, ``+ - * / // % **``,
  ``~``, ``x if y else z``, and ``%`` string formatting. A dict the template
  builds (a literal, ``dict()``) keeps its keys in the order the template
  gives them. A slice works as in Python: a range gives a range, and
  slicing a number, a dict or ``None`` raises. As in Jinja2, an expression
  of constants is computed when the template compiles. There, a slice that
  fails gives an undefined value: ``{{ (1)[1:] }}`` prints nothing.
* The globals ``range()``, ``dict()`` and ``namespace()``, and the Python
  methods of ``str``, ``int`` and ``float``, and ``get``, ``items``,
  ``keys``, ``values`` and ``copy`` of a dict and ``count``, ``index`` and
  ``copy`` of a list.
* Filters: ``abs``, ``capitalize``, ``center``, ``count``, ``d``/``default``,
  ``dictsort``, ``first``, ``float``, ``format``, ``indent``, ``int``,
  ``items``, ``join``, ``last``, ``length``, ``list``, ``lower``, ``map``,
  ``max``, ``min``, ``reject``, ``rejectattr``, ``replace``, ``reverse``,
  ``round``, ``select``, ``selectattr``, ``sort``, ``string``, ``sum``,
  ``title``, ``tojson``, ``trim``, ``truncate``, ``unique``, ``upper``,
  ``wordcount``.
* Tests: ``boolean``, ``defined``, ``divisibleby``, ``eq``/``equalto``/``==``,
  ``even``, ``false``, ``float``, ``ge``/``>=``, ``gt``/``greaterthan``/``>``,
  ``in``, ``integer``, ``iterable``, ``le``/``<=``, ``lower``,
  ``lt``/``lessthan``/``<``, ``mapping``, ``ne``/``!=``, ``none``, ``number``,
  ``odd``, ``sameas`` (with ``none``, ``true`` or ``false``), ``sequence``,
  ``string``, ``true``, ``undefined``, ``upper``.

Not supported, so the template fails: ``{% macro %}``, ``{% call %}``,
``{% include %}``, ``{% import %}``, ``{% extends %}``, ``{% block %}``,
``{% with %}``, ``{% autoescape %}``, recursive loops and ``loop.changed()``;
the filters ``attr``, ``batch``, ``escape``/``e``, ``filesizeformat``,
``forceescape``, ``groupby``, ``pprint``, ``random``, ``safe``, ``slice``,
``striptags``, ``urlencode``, ``urlize``, ``wordwrap`` and ``xmlattr``; the
tests ``callable``, ``escaped``, ``filter`` and ``test``; ``cycler()``,
``joiner()`` and ``lipsum()``; Python methods that change a value in place
(``list.append``, ``dict.update``, ...); printing a value Jinja2 prints
as a Python object's repr, such as a method, a generator (``map`` without
``list``) or ``dict.items()``; the global ``self`` (a variable you set
named ``self`` works); a string escape of a lone surrogate (``"\ud83d"``);
and most uses of ``tojson``'s result. That result is a Markup string, and
Markup escapes the other operand of its operators and methods
(``(1|tojson) + '<'`` is ``1&lt;``). gottp prints it, on its own or inside
a list, dict or tuple (as ``Markup('1')``), assigns it, joins it with
``~``, tests it with ``if``, ``defined``, ``undefined`` and ``none``, and
passes it through ``default``. Anything else fails: an operator, a
method, another filter or test, a subscript, or a loop over it.

A result's dict walks its keys in the order TTP's results added them
(#414): a printed dict (``{{ _data_ }}``) lists a record's fields in TTP's
order, and so do ``.items()``, ``.keys()`` and ``.values()``,
``{% for k in d %}``, and ``|join``, ``|list``, ``|first`` and the other
filters that iterate a dict. A dict whose order gottp doesn't know (one
passed to the parse, or one a custom function made) walks its keys
sorted. A dict the template builds keeps the template's order, as in
Jinja2. ``tojson`` sorts keys, as Jinja2's does.

n2g
---

Results drawn as a network diagram, as Python TTP's ``n2g`` formatter draws
it with the `N2G <https://github.com/dmulyalin/N2G>`_ library (0.3.x): the
yEd GraphML text, byte for byte
(`#277 <https://github.com/roc-ops/gottp/issues/277>`_).

The settings, as attributes or in the tag's body:

* ``module`` - ``yed`` (the default, in any case). ``drawio`` isn't ported:
  the template compiles with a warning and the parse fails. Another name
  returns the results unformatted, as TTP logs it and does.
* ``path`` - dot-separated path to the data in each result, walked as
  TTP's ``traverse`` walks it.
* ``method`` - ``from_list`` (the default: a list of links) or ``from_dict``
  (a dict with ``nodes``, ``links`` and ``edges`` lists). N2G's other
  methods (``from_csv``, ``layout``, ...) aren't ported and fail the parse.
* ``node_duplicates`` - ``skip`` (the default), ``log`` or ``update``: a
  node added again updates its labels, description, width and height,
  as N2G's ``update_node`` does.
* ``link_duplicates`` - ``skip`` (the default) or ``log``.
* ``method_kwargs`` - N2G's ``from_list`` and ``from_dict`` take none.
* ``algo`` - an igraph layout. Not ported: the parse fails.

A link has ``source`` and ``target`` (a node id, or a dict with ``id`` and
node settings such as ``top_label``, ``bottom_label``, ``label`` and
``description``), and may have ``label``, ``src_label``, ``trgt_label``,
``description``, ``url``, ``link_id`` and ``attributes``. A link's id is
the md5 of its labels and ends, as in N2G. gottp also fails the parse on:
a node with ``pic`` (an SVG node), and a node id or a value N2G formats
into its XML that holds ``&``, ``<``, ``"`` or a tab or line break. The new
tags and attributes of ``attributes`` are written in the order TTP's
results have them, as N2G writes them (#414).

**Example:**

.. code-block:: xml

   <group name="cdp*" expand="">
   Device ID: {{ target.id }}
     IP address: {{ target.top_label }}
   Interface: {{ src_label }},  Port ID (outgoing port): {{ trgt_label }}
   {{ source | set("hostname") }}
   </group>

   <output format="n2g" returner="file" filename="network.graphml">
   path = "cdp"
   module = "yed"
   node_duplicates = "update"
   method = "from_list"
   </output>

