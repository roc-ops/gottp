Lookup Tables
=============

Lookup tables allow to define a lookup dictionary that can be used to enrich results with additional information or reference results across different templates or groups to combine them. Lookup tables are used by the match variable functions ``lookup``, ``rlookup`` and ``gpvlookup`` and by the group function ``lookup``.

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
* ``ini`` - INI ``[section]`` and ``key = value`` (or ``key: value``) lines: each section is a table, so look values up with ``lookup("name.section")``, read by Python's configparser rules, as TTP reads it: ``[DEFAULT]`` options are added to every section, ``%(name)s`` is replaced with the option ``name`` of the section (or of ``[DEFAULT]``) and ``%%`` is a ``%``, an indented line goes on the value above it, and keys keep their case. A text with a key before any section, or a section or a key written twice, stops loading there, keeping what was read before, with a warning; a bad ``%`` reference fails the compile (`#307 <https://github.com/roc-ops/gottp/issues/307>`_)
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
is no ``add_field``. Without ``name``, ``template`` or ``group`` looks the
value up in parse results (see `Results as lookup tables`_ below).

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

The looked-up value is a copy, made once per parse: every match of the row in
a parse holds the same copy, as in TTP every match holds the table's own dict,
so a macro or output function that edits it edits it for all of them, and the
``yaml`` formatter writes it once with an anchor. The table itself, which every
parse shares, is never edited, so the next parse starts from the table as
loaded; in TTP the edit carries over to later parses.

**Group Function Lookup**

The group function ``lookup`` looks up the value of one of the record's keys
and adds what it finds to the record, as Python TTP's does. It is written as
the group attribute ``lookup=`` or in ``functions=``:

.. code-block:: xml

   <lookup name="apps" load="ini">
   [ips]
   10.0.0.1 = app_1
   </lookup>

   <group name="arp" lookup="'ip', name='apps.ips', add_field='app'">
   Internet {{ ip }} {{ mac }}
   </group>

For the data ``Internet 10.0.0.1 aaaa.bbbb.cccc`` this gives
``{"arp": {"ip": "10.0.0.1", "mac": "aaaa.bbbb.cccc", "app": "app_1"}}``.

``lookup(key, name=None, template=None, group=None, add_field=False,
replace=True, update=False)`` takes TTP's arguments, by position or by
keyword:

* ``key``: the record's key whose value is looked up. A record without it, or
  a value the table doesn't have, is kept as it is.
* ``name``: the table, a dotted path into the lookups as for the match
  function above (``apps.ips`` is the section ``ips`` of the lookup ``apps``),
  or a ``ParseOptions.Lookups`` table. Without ``name`` the record is kept as
  it is.
* ``add_field``: adds the value found as this field.
* ``update=True``: merges a dict found into the record.
* ``replace``: otherwise, and by default, the value found replaces the key's
  value. ``replace=False`` without ``add_field`` or ``update`` does nothing.

The value found is a copy, as for the match function. A call Python can't
bind to these parameters (``lookup=""``, an unknown keyword) fails the parse
with TTP's ``TypeError`` when it runs on a record. Without ``name``,
``template`` or ``group`` looks the value up in parse results (see `Results
as lookup tables`_). ``ParseStream`` refuses a group with ``lookup=``.

Results as lookup tables
------------------------

Without ``name``, the match and the group function ``lookup`` read their
table from parse results, as TTP's do
(`#306 <https://github.com/roc-ops/gottp/issues/306>`_):

* ``template="t.path"``: the results of the first template named ``t`` (a
  child ``<template name="t">``, or a template added to the parser), before
  its outputs run, as TTP runs every template's outputs after all of them
  are parsed: a ``per_input`` template's first input's results, or a
  ``per_template`` template's results. ``path`` is a dotted path into them.
  A template parsed later (or the template itself, before any of its inputs
  is done) has no results yet: the parse fails with TTP's ``IndexError``,
  to which gottp adds the template's name and "has no results yet: parsed
  later or not yet parsed". A name no template has finds nothing.
* ``group="g.path"`` in the group function: the results of the group ``g``
  (the top key ``g``) in the input being parsed, records saved so far,
  including earlier records of the same group; else in the template's
  earlier inputs' results (and, with the Python-style API, its results of
  earlier ``Parse()`` calls). A group later in the template has saved no
  records when an earlier group looks it up.
* ``group="g.path"`` in the match function: only the template's earlier
  inputs' results, as in TTP.

A template's "earlier inputs" are, with ``CompiledTemplate.Parse``, those
whose names sort first, as ``Inputs`` is a map and gottp parses inputs in
sorted name order; the Python-style API keeps the order they were added,
as TTP does. ``ClearResult`` clears the results a later ``Parse()`` looks
up, as TTP's ``clear_result`` does. The value a lookup finds is a copy, made
each time, where TTP gives the results' own dict, so an edit to it (in a
macro, say) doesn't edit the results it came from
(`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#a-lookups-result-is-a-copy-for-each-parse>`__).

.. code-block:: xml

   <group name="interfaces.{{ interface }}">
   interface {{ interface }}
    vrf forwarding {{ vrf }}
   </group>
   <group name="arp" lookup="interface, group='interfaces', update=True">
   Internet  {{ ip }}  {{ age | DIGIT }}   {{ mac }}  ARPA   {{ interface }}
   </group>

adds each ARP entry's interface's ``vrf``. A path into a value that isn't a
dict fails with TTP's ``AttributeError``, and the match function's lookup in
a list (an anonymous group's results) with ``TypeError``. ``ParseStream``
refuses a group whose match variable reads results this way.

Lookup tables from Go
---------------------

``ParseOptions.Lookups`` adds tables at parse time; a table there replaces a
``<lookup>`` with the same name. ``LoadLookupFromJSON``, ``LoadLookupFromYAML``,
``LoadLookupFromCSV`` and ``MergeLookups`` build them. See :doc:`../API reference`.
