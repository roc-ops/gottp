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
     - Results formatted in a pretty-printed, human-readable format (similar to Python pprint)
   * - ``tabulate`` ✅
     - Results formatted as a plain-text table with aligned columns
   * - ``excel`` ✅
     - Excel workbook (.xlsx), saved by ``returner="file"``
   * - ``jinja2`` ❌
     - Results rendered using Jinja2-style templates. ``format="jinja2"`` always fails in this release (#80)
   * - ``n2g`` ❌
     - Not implemented: ``format="n2g"`` fails with ``unknown output format: n2g`` (#80). The section below describes TTP's formatter

raw
---

If format is raw, no formatting will be applied and native Go structure will be returned, results will not be converted to string.

**Example:**

.. code-block:: xml

   <output format="raw" returner="self"/>

yaml
----

This formatter will run results through YAML encoder to produce YAML structured results.

**Example:**

.. code-block:: xml

   <output format="yaml" returner="terminal"/>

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

**Example:**

.. code-block:: xml

   <output format="table" returner="terminal"/>

tabulate
--------

Uses the table formatter's rows to draw a plain-text table, as TTP does with
the `tabulate <https://pypi.org/project/tabulate/>`_ module: gottp has a Go
port of python-tabulate 0.9.0, so the text is the same except where
KNOWN_DIFFERENCES says otherwise (dict key order in cells, ``"\x01"`` rows and
wide characters). The
first row is the headers. Number columns (``1``, ``-2.5``, ``1.50``, ``1e3``)
are aligned on the decimal point, other columns to the left, a column is
usually two wider than its header (``pretty`` adds no padding), trailing spaces are stripped and the text
has no final newline. A float column prints with ``floatfmt`` (``g`` by
default, so ``1.50`` prints as ``1.5``). A cell that holds a dict or a list
prints much as Python's ``str()`` of it (``{'ip': '1.1.1.1'}``; key order and
string escaping are #265). Widths count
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

``maxcolwidths`` and ``maxheadercolwidths`` (text wrapping) are not supported
and fail the parse (`#270 <https://github.com/roc-ops/gottp/issues/270>`_). So does an argument tabulate rejects (an unknown keyword,
a positional argument, ``headers``), as in TTP.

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

Results rendered using Jinja2-style templates. Template should be enclosed in output tag content.

.. warning::

   In this release gottp doesn't read the template from the tag body, so the
   example below fails the parse with ``jinja2 formatter requires template
   content`` (`#80 <https://github.com/roc-ops/gottp/issues/80>`_).

**Prerequisites:** Go pongo2 library (automatically included)

Within the template, the whole parsing results are passed in ``_data_`` variable.

**Example:**

.. code-block:: xml

   <output format="jinja2" returner="terminal">
   {% for input_result in _data_ %}
   {% for item in input_result %}
   Interface: {{ item.interface }}, IP: {{ item.ip }}
   {% endfor %}
   {% endfor %}
   </output>

n2g
---

Results formatted as network diagram XML. Supports GraphML (yEd) and draw.io formats.

.. warning::

   ``format="n2g"`` isn't implemented in this release: the parse fails with
   ``unknown output format: n2g`` (`#80 <https://github.com/roc-ops/gottp/issues/80>`_).

This formatter takes structured data (list of dictionaries with nodes/links) and generates network topology diagrams.

**Supported attributes:**

* ``module`` - Diagram format: ``yed`` (GraphML) or ``drawio`` (draw.io XML)
* ``path`` - Dot-separated path to results data
* ``method`` - Data loading method: ``from_list`` (default), ``from_dict``, ``from_csv``
* ``node_duplicates`` - How to handle duplicate nodes: ``skip`` (default), ``log``, ``update``
* ``link_duplicates`` - How to handle duplicate links: ``skip`` (default), ``log``, ``update``
* ``algo`` - Layout algorithm: ``grid``, ``kk`` (Kamada-Kawai-like)

**Example:**

.. code-block:: xml

   <output format="n2g" returner="file" filename="network.graphml">
   module = "yed"
   path = "cdp"
   method = "from_list"
   algo = "grid"
   </output>

