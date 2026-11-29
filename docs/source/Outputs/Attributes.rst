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

As in Python TTP, the output returns the formatted value only when the list
includes ``self``; with any other returners it returns its data unchanged.
``file`` and ``syslog`` write nothing in this release, so with them alone the
formatted value is not kept anywhere; the compiler warns.

**Example** (writes nothing in this release, #254):

.. code-block:: xml

   <output format="json" returner="file" url="/path/to/output" filename="results.json"/>

condition
---------

``condition="name, value"``

Run the output only when the template variable ``name`` equals ``value``, as
in Python TTP. Otherwise the output is skipped: its functions, formatter and
returners don't run, and it returns its data unchanged. The output runs on the
template's variables: its ``<vars>`` and the vars passed to ``Parse``, not the
values that ``record``, ``set`` or a getter such as ``gethostname`` give while
parsing (a ``<vars>`` variable whose value is a getter's name is undefined
here; a var passed to ``Parse`` is compared as text, even if it names a
getter).

Both are read as Python call arguments: a bare word is a string, ``1`` is an
int, ``'1'`` a string and ``True`` a bool, and they are compared with Python's
``==``, so ``level = 1`` doesn't equal ``'1'``. An undefined variable compares
as the string ``_undef_``. An empty ``condition=""`` is ignored; a condition
without exactly two values fails the compile (Python TTP raises
``ValueError`` when the output runs).

**Example:**

.. code-block:: xml

   <vars>mode = "prod"</vars>
   <output condition="mode, prod" format="json"/>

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

