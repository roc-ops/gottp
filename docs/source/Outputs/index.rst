Outputs
=======

Output system allows to format parsing results and return them to certain destinations.

Output tags can be defined within templates to automatically format and return results.

Output Formatters
-----------------

GoTTP supports the following output formatters:

* **raw** - Default formatter, results returned as-is
* **yaml** - Results transformed into YAML structured, multi-line text
* **json** - Results transformed into JSON structured, multi-line text
* **csv** - Results transformed into CSV spreadsheet format
* **table** - Results transformed into a list of lists, each list representing table row
* **pprint** - Results formatted in a pretty-printed, human-readable format
* **tabulate** - Results formatted as a plain-text table with aligned columns
* **excel** - Excel spreadsheet (.xlsx); writes no workbook in this release (`#254 <https://github.com/roc-ops/gottp/issues/254>`_)
* **jinja2** - Results rendered using Jinja2-style templates; ``format="jinja2"`` always fails in this release (#80)
* **n2g** - Not implemented: ``format="n2g"`` fails with ``unknown output format: n2g`` (#80)

Output Returners
----------------

GoTTP supports the following returners:

* **self** - Return result to calling function (default)
* **terminal** - Print results to terminal screen
* **file** - Save results to file; does nothing in this release (`#254 <https://github.com/roc-ops/gottp/issues/254>`_)
* **syslog** - Send results over UDP to Syslog server; does nothing in this release (#254)

Examples
--------

**JSON Output to Terminal**

.. code-block:: xml

   <output format="json" returner="terminal"/>

**YAML Output to File**

.. code-block:: xml

   <output format="yaml" returner="file" url="/path/to/output" filename="results.yaml"/>

**CSV Output**

.. code-block:: xml

   <output format="csv" returner="file" url="/path/to/output" filename="results.csv"/>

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
     - Formatter name (raw, json, yaml, csv, table, pprint, tabulate, excel, jinja2, n2g)
   * - ``returner``
     - Returner name (self, terminal; file and syslog do nothing in this release, #254)
   * - ``path``
     - Path to results data to format
   * - ``functions``
     - ``|``-separated list of output functions to apply; see :doc:`Functions`
   * - ``url``
     - File path for file returner
   * - ``filename``
     - Filename for file returner

.. toctree::
   :maxdepth: 2

   Attributes
   Formatters
   Returners
   Functions


Known differences
-----------------

These open issues affect outputs:

* formatter output from ``<output>`` gets an extra list level
  (`#98 <https://github.com/roc-ops/gottp/issues/98>`_);
* a group's ``output=`` results are merged into the main result instead of
  added as a separate item (`#110 <https://github.com/roc-ops/gottp/issues/110>`_);
* an ``<output>`` with its settings in the tag body is ignored
  (`#101 <https://github.com/roc-ops/gottp/issues/101>`_);
* ``format_attributes`` is ignored (`#102 <https://github.com/roc-ops/gottp/issues/102>`_);
* returner and ``condition=`` semantics (`#145 <https://github.com/roc-ops/gottp/issues/145>`_).
