Template Variables
==================

GoTTP supports definition of arbitrary variables using dedicated XML tags ``<v>``, ``<vars>``, or ``<variables>``. Within these tags variables can be defined in various formats and loaded using one of supported loaders. Variables can also be defined in external text files and loaded using ``include`` attribute.

Various values can be recorded in template variables before, during or after parsing. That additional data can be added to results, used for dynamic path constructions.

Variable Loaders
----------------

GoTTP supports the following variable loaders:

* **python** - Python-style variable definitions (default)
* **yaml** - YAML structured data
* **json** - JSON structured data
* **csv** - CSV formatted data
* **ini** - INI structured data

``load="text"`` with a body fails the compile with TTP's ``ValueError``, as
TTP's text loader returns the tag's text, which it can't add to the variables
(`#413 <https://github.com/roc-ops/gottp/issues/413>`_).

Examples
--------

**Python Format**

.. code-block:: xml

   <vars>
   hostname = "router1"
   default_vrf = "default"
   </vars>

Each line is ``name = value``, and a value is a Python literal or the name of
a variable defined above it. A dict, list or tuple may span several lines. A
body with no ``name = value`` line is read as one dict literal, as TTP's
``eval`` reads it:

.. code-block:: xml

   <vars>
   {"hostname": "router1", "default_vrf": "default"}
   </vars>

A body with no ``name = value`` line that isn't a dict literal (a list, an
expression, a call) loads nothing, with a ``GetWarnings()`` entry. In a string, an escape Python doesn't know, such as ``\s`` or ``\d``, stays as written, ``\\`` becomes ``\``, and ``r"..."`` keeps every backslash. So ``"\s+\d+"``, ``"\\s+\\d+"`` and ``r"\s+\d+"`` are the same regex for ``re("NAME")`` and ``ignore("NAME")``.

Not supported, unlike Python TTP: triple-quoted strings, ``\N{...}`` escapes,
and errors for
invalid literals (TTP drops the whole ``<vars>`` block; gottp keeps the value
as written). An expression such as ``1 + 2`` is kept as its text
(``"1 + 2"``), and a line that isn't ``name = value`` (``import os``) is
skipped, each with a ``GetWarnings()`` entry (in a named tag, see below). A body with a syntax error gottp finds (a bracket left open, ``x = (``, or closed wrongly, a string never closed, a line indented where no block starts, an indented body included) loads nothing, with a warning, as TTP logs the ``SyntaxError``. A bytes literal ``b"x"``, or a ``yaml``
``!!binary`` value, fails the compile, as gottp has no bytes value
(`#242 <https://github.com/roc-ops/gottp/issues/242>`_).

A dict or list is read as a Python literal first, so ``{"a": "x\/y"}`` keeps ``x\/y`` as Python does. One that is JSON but not Python (``{"a": true, "b": null}``), and a bare ``true``, ``false``, ``null`` or ``none``, is read as JSON with a warning from ``GetWarnings()``: Python TTP fails to load such a block (gottp extension).

Several ``<vars>`` tags
-----------------------

Every ``<vars>`` tag, named or not, adds its variables to the template's variables, in template order, so a later tag's value for a name replaces an earlier one's, as in Python TTP.

``<vars name="...">`` results
-----------------------------

A ``<vars>`` tag with a ``name`` attribute also saves its variables in the results, at the path ``name`` gives, as Python TTP's ``save_vars`` does:

* Once per input, with the input's values: a getter's result (see :doc:`Getters`) and the total of a ``count(var=...)`` (see the ``count`` match function) are saved, and a later tag's value for the same name.
* Only for an input where some group matched, or gave a default record. An input no group matched gets no ``<vars>`` entry.
* Before the input's group records, the paths in sorted order, like a record: with ``results="per_template"`` the entries of several inputs at one path make a list, and a group that saves at the same path adds its records after them.
* The path can hold ``{{ variables }}``: the tag's own variables (which are then not saved) or any template variable, such as a getter. A path that can't be formed is skipped.
* A variable a getter left undefined (``gethostname`` on text without a prompt) is left out.
* A tag that loads no variables (``{}`` in ``load="json"``, a body that is only a newline) saves nothing at its path, as in TTP (`#393 <https://github.com/roc-ops/gottp/issues/393>`_). A tag whose body TTP loads as ``None`` fails the compile with TTP's ``AttributeError: 'NoneType' object has no attribute 'keys'``: an empty body (``<vars name="v"></vars>``), a ``json`` body that doesn't parse or is ``null``, a ``yaml`` body that is null and a ``python`` body of only comments (`#403 <https://github.com/roc-ops/gottp/issues/403>`_). A named ``python`` body with a syntax error gottp finds fails the compile with that ``AttributeError`` too, as TTP loads it as ``None``. A named ``python`` body with a line that isn't ``name = value`` (``pass``, ``if x:``, ``x += 1``) or a value that isn't a literal (``1 + 2``) is also run as Python code, as a Starlark macro block: it loads when that gives the variables gottp's ``name = value`` reading gives, and fails the compile when it gives others or can't run, as TTP runs the code (`#413 <https://github.com/roc-ops/gottp/issues/413>`_).

**YAML Format**

.. code-block:: xml

   <vars load="yaml">
   hostname: router1
   default_vrf: default
   </vars>

A key written twice keeps its last value, as PyYAML reads it (and as Python's
``json`` reads JSON).

**JSON Format**

.. code-block:: xml

   <vars load="json">
   {
     "hostname": "router1",
     "default_vrf": "default"
   }
   </vars>

**CSV Format**

.. code-block:: xml

   <vars load="csv">
   key,value
   hostname,router1
   default_vrf,default
   </vars>

Each row is keyed by its first column, or by the column a ``key=`` attribute
names, and holds the row's other columns, as in TTP:
``{"hostname": {"value": "router1"}, "default_vrf": {"value": "default"}}``.
See the ``csv`` loader of :doc:`../Lookup Tables/Lookup Tables` for blank,
short and repeated rows. A ``key=`` that isn't a header loads nothing from the
tag, with a warning (TTP loads nothing, silently).

**INI Format**

.. code-block:: xml

   <vars load="ini">
   [defaults]
   hostname=router1
   default_vrf=default
   </vars>

Each section is a dict: ``{"defaults": {"hostname": "router1", ...}}``. The
text is read by Python's configparser rules, as TTP reads it (see the ``ini``
loader of :doc:`../Lookup Tables/Lookup Tables`): ``[DEFAULT]`` options go into
every section, ``%(name)s`` is interpolated and an indented line continues the
value above it.

A value with a bytes literal (``b = b"x"``) fails the compile: Python TTP loads
bytes, which gottp has no value for.

**Include from File**

.. code-block:: xml

   <vars load="yaml" include="/path/to/variables.yaml">
   </vars>

The file is loaded with the ``load`` loader, after the tag's own text (with
``ini``, before it). The path is found as for ``<lookup include=...>``: absolute
or relative to the working directory, or else inside ``TTP_TEMPLATES_DIR``, and
a directory loads every file in it. A path that names no file fails the
compile, where TTP loads the path's own text as data (with ``ini``, it skips
the file and loads the tag's text); in the browser editor, which has no file system, ``include`` always
fails.

Using Variables
---------------

Variables can be used in:

* match variable functions (``set``, ``re``, ``ignore``, ...);
* group functions (``set``, ``sformat``, ...);
* dynamic paths (``name="{{ hostname }}.interfaces"``);
* macros, through ``_ttp_["vars"]``
  (`#206 <https://github.com/roc-ops/gottp/issues/206>`_).

Variables come from the template's ``<vars>``, from the ``vars`` argument of
``Parse``, and from ``ParseOptions.Vars``, in that order of precedence (the
last wins). Each input gets its own copy, as in TTP; :doc:`Getters` describes
what ``record`` changes and where.

**Example:**

.. code-block:: xml

   <vars>
   default_vrf = "default"
   </vars>

   <group name="interfaces" set="default_vrf, vrf">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

Each record gets ``"vrf": "default"``.

.. toctree::
   :maxdepth: 2

   Attributes
   Getters

