How to Parse Show Commands Output
==================================

This guide shows how to parse output from network device show commands.

Basic Example
-------------

**Show Interface Output:**

.. code-block:: text

   GigabitEthernet0/0 is up, line protocol is up
     Internet address is 192.168.1.1/24
     Description: Uplink to core

**Template:**

.. code-block:: xml

   <group name="interfaces">
   {{ interface }} is {{ status }}, line protocol is {{ protocol }}
     Internet address is {{ ip }}/{{ mask }}
     Description: {{ description | PHRASE }}
   </group>

Handling Multiple Interfaces
----------------------------

**Show IP Route Output:**

.. code-block:: text

   C    192.168.1.0/24 is directly connected, GigabitEthernet0/0
   S    10.0.0.0/8 [1/0] via 192.168.1.254
   O    172.16.0.0/16 [110/2] via 192.168.1.254, 00:00:15, GigabitEthernet0/0

**Template:**

.. code-block:: xml

   <group name="routes">
   {{ code }}    {{ prefix }}/{{ mask }} {{ rest | ROW }}
   </group>

Multi-line Output
-----------------

.. code-block:: text

   Router#show version
   Cisco IOS Software, Version 15.1(4)M4
   Copyright (c) 1986-2012 by Cisco Systems, Inc.
   Compiled Wed 22-Aug-12 10:18 by prod_rel_team

**Template:**

.. code-block:: xml

   <group name="version">
   Cisco IOS Software, Version {{ version }}
   Copyright (c) {{ copyright | ORPHRASE }}
   Compiled {{ compiled_date | ORPHRASE }} by {{ compiled_by }}
   </group>

The group's first line starts the record, and the other lines add to it. A
plain variable is one word, so the values with spaces need ``ORPHRASE``. The
result, in TTP and gottp:

.. code-block:: json

   {"version": {"compiled_by": "prod_rel_team", "compiled_date": "Wed 22-Aug-12 10:18",
                "copyright": "1986-2012 by Cisco Systems, Inc.", "version": "15.1(4)M4"}}

Don't put ``{{ _start_ }}`` and ``{{ _end_ }}`` on lines of their own: such a
line matches only a blank line, so this group would give ``{}``.

Tips
----

1. Use ``ROW`` pattern for remaining line content
2. Use ``ORPHRASE`` or ``PHRASE`` for values with spaces
3. Use ``ignore`` to skip unwanted lines
4. Test with actual command output

