Attributes
==========

Output attributes control how results are formatted and returned.

name
----

``name="string"``

Uniquely identifies output within template.

format
------

``format="formatter_name"``

Formatter name to use. Supported formatters:

* ``raw`` - Default, results returned as-is
* ``json`` - JSON format
* ``yaml`` - YAML format
* ``csv`` - CSV format
* ``table`` - Table format (list of lists)
* ``pprint`` - Pretty-print format
* ``tabulate`` - Plain-text table format, as python-tabulate draws it
* ``excel`` - Excel spreadsheet format (.xlsx); writes no workbook in this release (`#254 <https://github.com/roc-ops/gottp/issues/254>`_)
* ``jinja2`` - Jinja2 template rendering; always fails in this release (`#80 <https://github.com/roc-ops/gottp/issues/80>`_)
* ``n2g`` - Not implemented in this release (#80)

**Example:**

.. code-block:: xml

   <output format="json" returner="terminal"/>

format_attributes
-----------------

``format_attributes="tablefmt='grid', floatfmt='.2f'"``

Arguments for the formatter, written as a Python call's arguments. The
``tabulate`` formatter passes them to tabulate, as TTP does; see
:doc:`Formatters`. Other formatters ignore them.

**Example:**

.. code-block:: xml

   <output format="tabulate" format_attributes="tablefmt='fancy_grid'"/>

returner
--------

``returner="returner_name"``

Returner name to use. Supported returners:

* ``self`` - Return to calling function (default)
* ``terminal`` - Print to terminal
* ``file`` - Save to file; does nothing in this release (`#254 <https://github.com/roc-ops/gottp/issues/254>`_)
* ``syslog`` - Send to Syslog server; does nothing in this release (#254)

**Example** (writes nothing in this release, #254):

.. code-block:: xml

   <output format="json" returner="file" url="/path/to/output" filename="results.json"/>

path
----

``path="path.to.results"``

Dot-separated path to results data to format. If not specified, all results are formatted.

**Example:**

.. code-block:: xml

   <output format="json" returner="terminal" path="interfaces"/>

functions
---------

``functions="function1 | function2"``

A ``|``-separated list of output functions to apply; see :doc:`Functions`.

url
---

``url="path"``

File path for file returner. Directory where file should be stored.

**Example** (writes nothing in this release, #254):

.. code-block:: xml

   <output format="json" returner="file" url="/path/to/output" filename="results.json"/>

filename
--------

``filename="name"``

Filename for file returner. Can contain time formatters (similar to Python strftime).

**Example** (writes nothing in this release, #254):

.. code-block:: xml

   <output format="json" returner="file" url="/path/to/output" filename="results_%Y-%m-%d.json"/>

