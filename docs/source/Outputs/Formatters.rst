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
     - Results formatted as Excel spreadsheet (.xlsx) with multiple tabs support
   * - ``jinja2`` ✅
     - Results rendered using Jinja2-style templates
   * - ``n2g`` ✅
     - Results formatted as network diagram XML (GraphML or draw.io format)

raw
---

If format is raw, no formatting will be applied and native Go structure will be returned, results will not be converted to string.

**Example:**

.. code-block:: xml

   <output format="raw" returner="self"/>
   </output>

yaml
----

This formatter will run results through YAML encoder to produce YAML structured results.

**Example:**

.. code-block:: xml

   <output format="yaml" returner="terminal"/>
   </output>

json
----

This formatter will run results through JSON encoder to produce JSON structured results.

The text is what Python TTP's formatter writes, ``json.dumps(data, sort_keys=True, indent=4, separators=(",", ": "))`` (#200, #208):

* keys sorted, four spaces of indent per level, ``[]`` and ``{}`` for an empty list and dict;
* ``&``, ``<``, ``>`` and ``/`` as they are, and every character after ``~`` (U+007E) as a ``\uXXXX`` escape, a surrogate pair above U+FFFF (``é`` is ``\u00e9``), as ``json.dumps`` does by default;
* a float as Python writes it: ``3.0``, ``2.5``, ``1e+16``, ``1e-05``, and ``NaN``, ``Infinity`` and ``-Infinity`` for nan and inf (not valid JSON, as in Python).

A whole number read from a JSON ``<lookup>``, ``<vars load="json">`` or JSON input stays an int (``5``), as Python's ``json.loads`` keeps it. So does a lookup table loaded with the Go functions ``LoadLookupFromJSON`` or ``LoadLookupsFromJSON``, and the editor's lookups and vars panes. An integer too large for int64 keeps every digit. A float64 that a Go caller puts in ``ParseOptions.Lookups`` or the vars (for example from ``json.Unmarshal``) is a float, so a whole one is written ``5.0``.

Where gottp's text can differ from TTP's: a macro that returns a dict with int keys gets them written as their digits but sorted as strings (``"10"``, ``"100"``, ``"9"``), where Python sorts them as numbers (``"9"``, ``"10"``, ``"100"``), since a Go map key is a string. Other non-string keys are written as Python writes them: ``"true"``, ``"false"``, ``"null"`` and a float's repr.

**Example:**

.. code-block:: xml

   <output format="json" returner="terminal"/>
   </output>

csv
---

Uses table formatter results to emit CSV spreadsheet format.

**Example:**

.. code-block:: xml

   <output format="csv" returner="file" url="/path/to/output" filename="results.csv"/>
   </output>

table
-----

Results transformed into a list of lists, each list representing table row. Used by CSV formatter.

**Example:**

.. code-block:: xml

   <output format="table" returner="terminal"/>
   </output>

excel
-----

Results formatted as Excel spreadsheet (.xlsx file). Supports multiple tabs, custom headers, and styling.

**Prerequisites:** Go excelize library (automatically included)

This formatter uses the table formatter to construct table structure, then writes it to an Excel file.

**Supported attributes:**

* ``path`` - Dot-separated path to results data
* ``headers`` - Comma-separated list of table headers
* ``missing`` - Value to use for missing cells (default: empty string)
* ``key`` - Key name to transform dictionary to list
* ``tab_name`` - Name of the Excel tab (default: "Sheet1")
* ``update`` - Whether to update existing file (default: false)

**Example:**

.. code-block:: xml

   <output format="excel" returner="file" url="/path/to/output" filename="results.xlsx"/>

jinja2
------

Results rendered using Jinja2-style templates. Template should be enclosed in output tag content.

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

**Prerequisites:** None (pure Go implementation)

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

