Forming Results Structure
=========================

The results structure comes from group names, dynamic paths and path formatters, as in Python TTP. The examples use the data ``interface Loopback0`` / `` ip address 192.168.0.1`` / ``interface Vlan100`` / `` ip address 10.0.0.1``.

Group Names
-----------

Group names determine the structure of results. Each group produces results that are organized according to its name.

**Simple Group Name:**

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
   </group>

Results:

.. code-block:: json

   {
     "interfaces": [
       {"interface": "Loopback0"},
       {"interface": "Vlan100"}
     ]
   }

**Nested Group Names:**

.. code-block:: xml

   <group name="devices.interfaces">
   interface {{ interface }}
   </group>

Results:

.. code-block:: json

   {
     "devices": {
       "interfaces": [
         {"interface": "Loopback0"},
         {"interface": "Vlan100"}
       ]
     }
   }

Dynamic Paths
-------------

Group names can contain match variables to form dynamic paths. A variable
used in the path becomes a key and is removed from the record, as in TTP:

.. code-block:: xml

   <group name="interfaces.{{ interface }}">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

Results:

.. code-block:: json

   {
     "interfaces": {
       "Loopback0": {"ip": "192.168.0.1"},
       "Vlan100": {"ip": "10.0.0.1"}
     }
   }

Path Formatters
---------------

A ``*`` or ``**`` at the end of a path segment makes it a list or a dict:

.. code-block:: xml

   <group name="interfaces*">
   interface {{ interface }}
   </group>

gives a list even for one record. See :doc:`Path formatters`.

Anonymous Groups
----------------

A child group without a name is saved at its parent's path, as separate
records, as in TTP. See :doc:`Anonymous group`.

Null Path Name
--------------

A child group named ``_`` adds its values to the parent's record without a
level of its own. See :doc:`Null path name attribute`.

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
    <group name="_">
    ip address {{ ip }}
    </group>
   </group>

Results:

.. code-block:: json

   {
     "interfaces": [
       {"interface": "Loopback0", "ip": "192.168.0.1"},
       {"interface": "Vlan100", "ip": "10.0.0.1"}
     ]
   }

.. toctree::
   :maxdepth: 2

   Group Name Attribute
   Dynamic Path
   Path formatters
   Anonymous group
   Null path name attribute

