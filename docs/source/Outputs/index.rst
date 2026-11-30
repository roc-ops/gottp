Outputs
=======

Output system allows to format parsing results and return them to certain destinations.

Output tags can be defined within templates to automatically format and return results.

An output runs on the template's results as a whole: with
``results="per_input"`` (the default), the list of each input's results. Its
functions run first, then its formatter, and what it returns replaces the
template's results. So with a formatter, the template's item in ``Result()`` is
the formatted text itself: ``["<json text>"]`` for one template, as in Python
TTP. Several outputs run in turn, each on what the one before returned.

``returner`` is a comma-separated list, as in Python TTP. The output returns
what its functions and formatter made only when the list includes ``self``
(the default); otherwise it returns its data as it came in. So with
``returner="terminal"`` the formatted text is printed, followed by a newline,
and the results are left as they were before the output; without a format,
the results are printed much as Python's ``str()`` prints them, with dict
keys sorted (quotes and backslashes inside strings aren't escaped yet). An unknown returner is ignored. ``file`` writes the value to a file and
``syslog`` sends it to syslog servers, as in Python TTP: both have side
effects whenever the template is parsed (see :doc:`Returners`).

``condition="name, value"`` runs the output only when the template variable
``name`` equals ``value``; otherwise the output is skipped and returns its data
unchanged. See :doc:`Attributes`.

A group's ``output=`` attribute runs outputs on that group's results only; see
:doc:`../Groups/Attributes`.

``<o>`` and ``<out>`` are short names for ``<output>``, as in Python TTP.

Settings in the tag body
------------------------

An output's settings can also be written in the tag body, as in Python TTP.
The body is read with the loader the ``load`` attribute names: ``python`` (the
default) reads ``name = value`` lines with Python values (or, with no such
line, one Python literal), and ``yaml`` and ``json`` read those formats.
``ini`` reads ``[section]`` blocks, so each section is one setting whose value
is a dict, which no formatter uses; a key before any section header doesn't
load, as in Python TTP. A setting in the body overrides the attribute of the
same name:

.. code-block:: xml

   <output format="yaml">
   format = "csv"
   path = "interfaces"
   headers = ["interface", "ip"]
   strict = False
   </output>

Here the output is a ``csv`` one. Body values keep their Python types, so
``strict = False`` is the bool ``False`` (the attribute ``strict="False"`` is a
string, which leaves strict on, as in TTP) and ``headers`` is a list.

With ``load="text"``, and with ``format="jinja2"`` (whose body is the jinja2
template), the body is not settings. A body that doesn't load as a dict leaves
the attributes as they are. The ``is_equal`` function compares the results
with the body: any non-empty value the body loads, else its text (see
:doc:`Functions`).

``include=`` names a file (or a directory, whose files are all read) whose
settings are loaded with the body's, as in Python TTP: its text is added
after the body's, so its settings win over the body's, except with ``ini``,
which reads the file first and the body over it. A path is found as for
``<vars include=...>``; one that names no file fails the compile.
``load="text"`` and ``format="jinja2"`` ignore it, as in TTP.

.. code-block:: xml

   <output load="yaml" include="outputs/json.yaml"/>

Output Formatters
-----------------

GoTTP supports the following output formatters:

* **raw** - Default formatter, results returned as-is
* **yaml** - Results transformed into YAML structured, multi-line text
* **json** - Results transformed into JSON structured, multi-line text
* **csv** - Results transformed into CSV spreadsheet format
* **table** - Results transformed into a list of lists, each list representing table row
* **pprint** - Results formatted as Python's ``pprint.pformat(data, indent=4)``
* **tabulate** - Results formatted as a plain-text table with aligned columns
* **excel** - Excel workbook (.xlsx), saved by the file returner
* **jinja2** - Results rendered with a Jinja2 template from the output tag's text (a subset of Jinja2)
* **n2g** - yEd network diagram, as N2G draws it; draw.io and layouts aren't ported (#277)

Output Returners
----------------

GoTTP supports the following returners:

* **self** - Return result to calling function (default)
* **terminal** - Print results to terminal screen
* **file** - Save results to a file
* **syslog** - Send results over UDP to syslog servers

Examples
--------

**JSON Output to Terminal**

.. code-block:: xml

   <output format="json" returner="terminal"/>

**YAML Output to Terminal**

.. code-block:: xml

   <output format="yaml" returner="terminal"/>

**CSV Output to Terminal**

.. code-block:: xml

   <output format="csv" returner="terminal"/>

**Raw Output**

.. code-block:: xml

   <output format="raw" returner="self"/>

Output Attributes
-----------------

.. list-table:: Output attributes
   :widths: 15 85
   :header-rows: 1

   * - Attribute
     - Description
   * - ``name``
     - Uniquely identifies output within template
   * - ``format``
     - Formatter name (raw, json, yaml, csv, table, pprint, tabulate, excel, jinja2, n2g); another name warns and the output isn't formatted
   * - ``returner``
     - Returner names, comma-separated (self, terminal, file, syslog)
   * - ``path``
     - Path to results data to format
   * - ``functions``
     - ``|``-separated list of output functions to apply; see :doc:`Functions`
   * - ``traverse``, ``dict_to_list``, ``is_equal``, ``macro``, ``deepdiff``
     - An output function written as an attribute, with its arguments as the value; run in attribute order with ``functions``; see :doc:`Attributes`
   * - ``condition``
     - ``"name, value"``: run the output only when template variable ``name`` equals ``value``
   * - ``format_attributes``
     - The formatter's arguments; for ``tabulate``, tabulate's keyword arguments such as ``tablefmt='grid'``; see :doc:`Formatters`
   * - ``url``
     - Folder for the file returner and the excel formatter (default ``./Output/``)
   * - ``filename``
     - Filename for the file returner and the excel formatter

.. toctree::
   :maxdepth: 2

   Attributes
   Formatters
   Returners
   Functions

