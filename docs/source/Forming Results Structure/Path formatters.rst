Path Formatters
===============

A ``*`` or ``**`` at the end of a path segment sets the type of the structure
at that segment. Write it right after the segment name (``interfaces*``), not
as a segment of its own: ``interfaces.*`` makes a segment named ``""``, in TTP
and gottp alike.

The examples use this data:

.. code-block:: text

   interface Loopback0
   interface Vlan100

Asterisk (*)
------------

The segment is always a list, even with one record:

.. code-block:: xml

   <group name="interfaces*">
   interface {{ interface }}
   </group>

.. code-block:: json

   {"interfaces": [{"interface": "Loopback0"}, {"interface": "Vlan100"}]}

Double Asterisk (**)
--------------------

The segment is always a dict, never a list:

.. code-block:: xml

   <group name="interfaces**">
   interface {{ interface }}
   </group>

.. code-block:: json

   {"interfaces": {"interface": "Loopback0"}}

With several records that have the same keys, both TTP and gottp keep the
first record's values, as above. ``**`` suits groups whose records each add
different keys to one dict.

Combining with Dynamic Paths
----------------------------

.. code-block:: xml

   <group name="devices.{{ device }}.interfaces*">
   device {{ device }} interface {{ interface }}
   </group>

On ``device r1 interface Gi1`` / ``device r1 interface Gi2``:

.. code-block:: json

   {"devices": {"r1": {"interfaces": [{"interface": "Gi1"}, {"interface": "Gi2"}]}}}
