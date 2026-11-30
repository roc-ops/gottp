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
* ``excel`` - Excel workbook (.xlsx), saved by ``returner="file"``
* ``jinja2`` - Jinja2 template rendering, with the template in the tag's text (a subset of Jinja2; see :doc:`Formatters`)
* ``n2g`` - yEd network diagram, as N2G draws it; draw.io and layouts aren't ported (`#277 <https://github.com/roc-ops/gottp/issues/277>`_)

A name that isn't a formatter, such as ``format="nosuch"`` or
``format="traverse"``, compiles with a warning, and the output runs without
a formatter: its functions and returners still run, and the data goes
through unformatted, as in Python TTP, which logs ``output.run: unsupported
formatter``. A custom output function of that name (``Functions.Output``)
is used as the formatter.

**Example:**

.. code-block:: xml

   <output format="json" returner="terminal"/>

format_attributes
-----------------

``format_attributes="tablefmt='grid', floatfmt='.2f'"``

Arguments for the formatter, written as a Python call's arguments. The
``tabulate`` formatter passes them to tabulate, as TTP does; see
:doc:`Formatters`. Other formatters ignore them. Like a function's
arguments, they can be Python expressions, which gottp evaluates as TTP
does: ``tablefmt=f'grid'``, ``floatfmt='.'+'2f'`` and
``**{'tablefmt': 'grid'}`` all work (see "Arguments" in
:doc:`../Match Variables/Functions`). As in TTP, they are evaluated when
the template compiles, whatever the format: ``format_attributes="1/0"``
fails the compile.

**Example:**

.. code-block:: xml

   <output format="tabulate" format_attributes="tablefmt='fancy_grid'"/>

returner
--------

``returner="returner_name"``

Returner name to use. Supported returners:

* ``self`` - Return to calling function (default)
* ``terminal`` - Print to terminal
* ``file`` - Save to a file
* ``syslog`` - Send to syslog servers over UDP

The attribute is a comma-separated list (``returner="file, self"``). As in
Python TTP, the output returns the formatted value only when the list
includes ``self``; with any other returners it returns its data unchanged.
``file`` and ``syslog`` have side effects whenever the template is parsed;
see :doc:`Returners`.

**Example:**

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

Output functions as attributes
------------------------------

``traverse="path"``, ``dict_to_list="key_name='k'"``, ``is_equal=""``,
``macro="name"``, ``deepdiff="..."``, ``validate="..."``,
``validate_yangson="..."``

Each output function can be written as an attribute, whose value is the
function's arguments: ``traverse="interfaces"`` runs
``traverse(interfaces)``. As in Python TTP, the function attributes and the
``functions`` attribute run in the order the tag writes them (then the
settings in the tag's body, in body order), all before the formatter. A
value Python TTP can't read as arguments, such as ``traverse="'a"``, fails
the compile. A setting named after a custom output function
(``Functions.Output``), such as ``myfn="'x'"``, runs it the same way, as in
TTP. See :doc:`Functions`.

**Example:**

.. code-block:: xml

   <output traverse="interfaces" format="csv"/>

url
---

``url="path"``

File path for file returner. Directory where file should be stored.

**Example:**

.. code-block:: xml

   <output format="json" returner="file" url="/path/to/output" filename="results.json"/>

filename
--------

``filename="name"``

Filename for the file returner and the excel formatter. Its Python ``strftime`` directives (``%Y``) are filled when the output runs, and for the file returner its ``{name}`` fields are filled from the template's variables (see :doc:`Returners`).

**Example:**

.. code-block:: xml

   <output format="json" returner="file" url="/path/to/output" filename="results_%Y-%m-%d.json"/>

