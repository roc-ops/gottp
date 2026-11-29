How to Parse Text Tables
========================

This guide shows how to parse text tables with GoTTP.

Basic Table
-----------

**Table Data:**

.. code-block:: text

   Interface          IP-Address      OK? Method Status                Protocol
   GigabitEthernet0/0 192.168.1.1     YES NVRAM  up                    up
   GigabitEthernet0/1 10.0.0.1        YES NVRAM  up                    up

**Template:**

.. code-block:: xml

   <group name="interfaces">
   {{ interface }} {{ ip | IP }} {{ ok }} {{ method }} {{ status }} {{ protocol }}
   </group>

A run of spaces in the template matches any run of spaces in the data, so the
column widths don't matter. Each data line is one record:

.. code-block:: json

   {"interfaces": [
     {"interface": "GigabitEthernet0/0", "ip": "192.168.1.1", "method": "NVRAM",
      "ok": "YES", "protocol": "up", "status": "up"},
     {"interface": "GigabitEthernet0/1", "ip": "10.0.0.1", "method": "NVRAM",
      "ok": "YES", "protocol": "up", "status": "up"}
   ]}

Skip the Header Row
-------------------

A pattern that the header can't match skips it. Above, ``IP`` doesn't match
``IP-Address``. With ``{{ ip }}`` (``WORD``) instead, the header row becomes a
record too, in TTP and gottp alike.

Rest of the Line
----------------

``ROW`` takes the rest of the line, spaces included:

.. code-block:: xml

   <group name="interfaces">
   {{ interface }} {{ ip | IP }} {{ rest | ROW }}
   </group>

gives ``"rest": "YES NVRAM  up                    up"``. ``PHRASE`` needs two
or more words separated by single spaces, so it doesn't fit a one-word column
like ``GigabitEthernet0/0``.

Fixed-width Columns
-------------------

For a table whose columns can be empty or hold spaces, use ``_headers_`` (see
:doc:`../Match Variables/Indicators`): the header row gives the column widths
and names.

.. code-block:: xml

   <group name="interfaces">
   Interface          IP-Address      OK? Method Status                Protocol {{ _headers_ }}
   </group>

gives records keyed by the headers
(``{"Interface": "GigabitEthernet0/0", "IP-Address": "192.168.1.1", "OK?": "YES", ...}``).
gottp accepts headers that aren't Python identifiers, such as ``IP-Address``
and ``OK?``; Python TTP raises on them.

Tips
----

1. Use a specific pattern (``IP``, ``DIGIT``, ``MAC``) for one column so the
   header row doesn't match.
2. Use ``ROW`` for the remaining columns.
3. Use ``_headers_`` for fixed-width tables.
