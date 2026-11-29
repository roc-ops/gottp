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

* ``python`` - ``name = value`` lines. A body that is one bare dict literal loads nothing in gottp, where TTP reads it (`#247 <https://github.com/roc-ops/gottp/issues/247>`_); use ``json`` for that
* ``yaml`` - Relies on YAML parser to load YAML structured data
* ``json`` - Used to load JSON formatted variables data
* ``ini`` - INI structured file (using configparser)
* ``csv`` - CSV formatted data loaded with CSV parser

If load is CSV, first column by default will be used to create lookup dictionary. It is possible to supply ``key`` with column name that should be used as keys for row data. If any other type of load provided (e.g., python or yaml), that data must have a dictionary structure, where keys will be compared against match result and on success data associated with given key will be included in results.

**Example:**

.. code-block:: xml

   <lookup name="ip_table" load="yaml">
   '10.0.0.1': 'host1'
   '10.0.0.2': 'host2'
   </lookup>

include
-------

``include="path"``

Specifies location of the file to load lookup table from. A YAML file loads; a
CSV file doesn't in this release
(`#96 <https://github.com/roc-ops/gottp/issues/96>`_).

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
``lookup("ip_table", add_field="info")``.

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
