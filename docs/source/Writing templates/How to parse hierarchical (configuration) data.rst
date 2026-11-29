How to Parse Hierarchical (Configuration) Data
===============================================

This guide shows how to parse hierarchical configuration data using nested groups.

Basic Nested Groups
-------------------

**Configuration Data:**

.. code-block:: text

   interface Loopback0
    ip address 192.168.0.1 255.255.255.0
    description Management loopback
   !
   interface GigabitEthernet0/0
    ip address 10.0.0.1 255.255.255.0
    description Uplink
   !

**Template with Nested Groups:**

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
    <group name="ip_config">
    ip address {{ ip }} {{ mask }}
    </group>
    <group name="description">
    description {{ description | ORPHRASE }}
    </group>
   </group>

Results (TTP and gottp):

.. code-block:: json

   {
     "interfaces": [
       {
         "interface": "Loopback0",
         "ip_config": {"ip": "192.168.0.1", "mask": "255.255.255.0"},
         "description": {"description": "Management loopback"}
       },
       {
         "interface": "GigabitEthernet0/0",
         "ip_config": {"ip": "10.0.0.1", "mask": "255.255.255.0"},
         "description": {"description": "Uplink"}
       }
     ]
   }

``ORPHRASE`` matches one word or several (``Uplink``); ``PHRASE`` needs at
least two. Each child line is indented as in the data: one space here, and an
indented template line matches only that indent.

Merging Child Values into the Parent
------------------------------------

Name a child group ``_`` to add its values to the parent's record. An
anonymous child group (no ``name``) doesn't do this: its records are saved as
separate items next to the parent's, as in TTP.

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
    <group name="_">
    ip address {{ ip }} {{ mask }}
    </group>
    <group name="_">
    description {{ description | ORPHRASE }}
    </group>
   </group>

Results:

.. code-block:: json

   {
     "interfaces": [
       {
         "interface": "Loopback0",
         "ip": "192.168.0.1",
         "mask": "255.255.255.0",
         "description": "Management loopback"
       },
       {
         "interface": "GigabitEthernet0/0",
         "ip": "10.0.0.1",
         "mask": "255.255.255.0",
         "description": "Uplink"
       }
     ]
   }

Deep Nesting
------------

**BGP Configuration:**

.. code-block:: text

   router bgp 65000
    neighbor 10.0.0.1 remote-as 65001
     description Peer to AS65001
    neighbor 10.0.0.2 remote-as 65002
     description Peer to AS65002

**Template:**

.. code-block:: xml

   <group name="bgp">
   router bgp {{ asn }}
    <group name="neighbors">
    neighbor {{ neighbor }} remote-as {{ remote_as }}
     <group name="_">
     description {{ description | PHRASE }}
     </group>
    </group>
   </group>

Results:

.. code-block:: json

   {"bgp": {"asn": "65000", "neighbors": [
     {"description": "Peer to AS65001", "neighbor": "10.0.0.1", "remote_as": "65001"},
     {"description": "Peer to AS65002", "neighbor": "10.0.0.2", "remote_as": "65002"}
   ]}}

Using _start_ and _end_ with Nested Groups
-------------------------------------------

When using ``_start_`` indicators in nested groups, patterns after the ``_start_`` pattern will only match within blocks started by the ``_start_`` pattern:

.. code-block:: xml

   <group name="ipv4_afi">
    address-family ipv4 unicast {{ _start_ }}
     route-policy {{ RPL_IN }} in
     route-policy {{ RPL_OUT }} out
   </group>

The ``route-policy`` lines only add to a record that
``address-family ipv4 unicast`` started. On

.. code-block:: text

    address-family ipv4 labeled-unicast
     route-policy A in
    address-family ipv4 unicast
     route-policy B in
     route-policy C out

the result is ``{"ipv4_afi": {"RPL_IN": "B", "RPL_OUT": "C"}}``, in TTP and
gottp: ``A`` comes before the start line and is dropped.

Tips
----

1. Use nested groups to match hierarchical structure.
2. Name a child group ``_`` to merge its values into the parent.
3. Indent template lines exactly as the data is indented.
4. A group's first line and its ``_start_`` lines start records; other lines
   only add to the current record.

