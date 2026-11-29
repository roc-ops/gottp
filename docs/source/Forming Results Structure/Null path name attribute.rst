Null Path Name Attribute
========================

A child group named ``_`` adds its values to the parent's record instead of
making a level of its own:

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
    <group name="_">
    ip address {{ ip }}
    </group>
   </group>

On ``interface Loopback0`` / `` ip address 192.168.0.1`` / ``interface Vlan100``
/ `` ip address 10.0.0.1`` this gives, in TTP and gottp:

.. code-block:: json

   {
     "interfaces": [
       {"interface": "Loopback0", "ip": "192.168.0.1"},
       {"interface": "Vlan100", "ip": "10.0.0.1"}
     ]
   }

A ``_`` segment never appears in a result path or a source map's
``ResultPath``.

``name=""`` is not the null path
--------------------------------

An empty name is different. As in Python TTP, a child ``<group name="">``
saves its records under the key ``""`` in the parent's record
(``[{"": {"ip": ...}, "interface": "Loopback0"}]``). Use ``name="_"`` for the
null path. A top group's ``name=""`` is anonymous, like a group without
``name``.

In a source map, the ``ResultPath`` of such a child's match ends with the
empty key after a ``.``: ``p[0].`` is the ``""`` key in the first record of
the group ``p``.
