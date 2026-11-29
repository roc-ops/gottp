Lookup Tables
=============

Lookup tables allow to define a lookup dictionary that can be used to enrich results with additional information or reference results across different templates or groups to combine them. Lookup tables are used by the match variable functions ``lookup``, ``rlookup`` and ``gpvlookup``. Python TTP's group ``lookup`` function isn't supported in gottp (`#75 <https://github.com/roc-ops/gottp/issues/75>`_).

Lookup Table Attributes
-----------------------

.. list-table:: Lookup table attributes
   :widths: 10 90
   :header-rows: 1

   * - Name
     - Description
   * - ``name``
     - Name of the lookup table to reference in match variable ``lookup`` function
   * - ``load``
     - Name of the loader to use to load lookup text
   * - ``include``
     - Specifies location of the file to load lookup table from
   * - ``key``
     - If CSV loader used, ``key`` specifies column name to use as a key
   * - ``database``
     - Not supported in templates. Load tables in Go and pass them in ``ParseOptions.Lookups`` instead

name
----

``name="lookup_table_name"``

String to use as a name for lookup table. This is a required attribute; without it lookup data will not be loaded.

**Example:**

.. code-block:: xml

   <lookup name="ip_table">
   ...
   </lookup>

load
----

``load="loader_name"``

Name of the loader to use to render supplied variables data. Default is ``python``.

Supported loaders:

* ``python`` - ``name = value`` lines whose values are Python literals, or one dict literal (``{"10.0.0.1": "host1"}``), which TTP reads with ``eval``. A value that names an earlier variable is its value. TTP runs the body as Python code; gottp reads only these literals, and a body it can't read (an expression such as ``1 + 2``, a call, a list) loads no table, with a compile warning
* ``yaml`` - YAML, as PyYAML's ``safe_load`` reads it: a key written twice keeps its last value
* ``json`` - JSON; a key written twice keeps its last value, as in Python
* ``ini`` - INI ``[section]`` and ``key = value`` (or ``key: value``) lines: each section is a table, so look values up with ``lookup("name.section")``
* ``csv`` - CSV formatted data loaded with CSV parser

If load is CSV, each row is keyed by its first column, or by the column ``key`` names, and holds the row's other columns; a blank row is skipped, a later row with the same key replaces an earlier one, and a row shorter than the headers has only the columns it has. A ``key`` that isn't a header, or a row with more columns than the headers, fails the compile (TTP loads no table for the first and fails on the second); in ``<vars>`` they load nothing, with a warning. A quoted field that spans lines keeps its newline, which TTP drops. If any other type of load provided (e.g., python or yaml), that data must have a dictionary structure, where keys will be compared against match result and on success data associated with given key will be included in results.

**Example:**

.. code-block:: xml

   <lookup name="ip_table" load="yaml">
   '10.0.0.1': 'host1'
   '10.0.0.2': 'host2'
   </lookup>

include
-------

``include="path"``

Specifies the file to load the lookup table from, with the ``load`` loader, as
in TTP: a path absolute or relative to the working directory, or else inside the
directory the ``TTP_TEMPLATES_DIR`` environment variable names. A directory
(relative to the working directory) loads every file in it, in name order. The
file's text goes after the tag's own text, so with ``yaml`` or ``json`` a key
in the file overrides the same key in the tag; with ``ini`` the file is read
first and the tag's text over it. A directory entry that is a symlink to a
file is read, as in TTP. A path that names no file fails the compile, with every
loader: TTP loads the path's own text as the table with ``python``, ``yaml``,
``json`` and ``csv``, and with ``ini`` skips the file and loads only the tag's
text, silently. In the browser editor, which has no file system, ``include``
fails the same way.

**Example:**

.. code-block:: xml

   <lookup name="ip_table" load="yaml" include="/path/to/lookup.yaml">
   </lookup>

key
---

``key="column_name"``

If CSV loader is used, ``key`` specifies column name to use as a key for lookup dictionary.

**Example:**

.. code-block:: xml

   <lookup name="ip_table" load="csv" key="ip_address">
   ip_address,hostname,location
   10.0.0.1,host1,datacenter1
   10.0.0.2,host2,datacenter2
   </lookup>

Using Lookup Tables
-------------------

**Match Variable Lookup**

.. code-block:: xml

   <lookup name="ip_table" load="yaml">
   '10.0.0.1': 'host1'
   '10.0.0.2': 'host2'
   </lookup>

   <group name="interfaces">
   interface {{ interface }}
    ip address {{ ip | lookup("ip_table", add_field="hostname") }}
   </group>

On ``interface Gi1`` / `` ip address 10.0.0.1`` this gives
``{"hostname": "host1", "interface": "Gi1", "ip": "10.0.0.1"}``, in TTP and
gottp. Without ``add_field`` the looked-up value replaces the match. With a
CSV table the added field is the row's other columns:

.. code-block:: xml

   <lookup name="ip_table" load="csv" key="ip_address">
   ip_address,hostname,location
   10.0.0.1,host1,dc1
   </lookup>

gives ``"info": {"hostname": "host1", "location": "dc1"}`` with
``lookup("ip_table", add_field="info")``, and without ``add_field`` the match
becomes ``{"hostname": "host1", "location": "dc1"}``.

``lookup`` takes TTP's arguments: ``lookup(name, template, group, add_field)``,
by position or by keyword (``lookup(name="ip_table")``). ``add_field=False``
is no ``add_field``. ``template`` and ``group`` (looking up in other results)
are not supported (`#306 <https://github.com/roc-ops/gottp/issues/306>`_).

The name is a dotted path into the lookup's data, as in TTP: with

.. code-block:: xml

   <lookup name="aux" load="yaml">
   ports:
     Gi1: uplink
   </lookup>

``lookup("aux.ports", add_field="desc")`` looks the match up in the table
``ports`` of the lookup ``aux``. This is how an ``ini`` section, or a dict in a
``python`` lookup, is used as a table. When no lookup is named ``aux``, gottp
looks for a lookup named ``aux.ports`` (``<lookup name="aux.ports">``, or a
``ParseOptions.Lookups`` table), which TTP never finds.

The looked-up value is a copy: a macro or output function that edits it edits
only that match's result, not the table, which every parse shares. In TTP the
edit shows in every match of the row.

**Group Function Lookup (not supported)**

Python TTP's group ``lookup`` (``functions="lookup('ip', name='ip_table',
add_field='hostname')"``, with its ``template``, ``group``, ``replace`` and
``update`` parameters) is not supported in gottp
(`#75 <https://github.com/roc-ops/gottp/issues/75>`_). It is skipped, so the
field isn't added. The ``functions=`` form warns at compile time; the
``lookup=`` attribute doesn't. Use the match variable
``lookup`` above.

Lookup tables from Go
---------------------

``ParseOptions.Lookups`` adds tables at parse time; a table there replaces a
``<lookup>`` with the same name. ``LoadLookupFromJSON``, ``LoadLookupFromYAML``,
``LoadLookupFromCSV`` and ``MergeLookups`` build them. See :doc:`../API reference`.
