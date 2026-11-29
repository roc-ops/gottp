Doc Tag
=======

Doc tag allows to add documentation or comments to templates. The content of doc tags is stored but does not affect template parsing or execution.

Usage
-----

Doc tags can be used to document templates, groups, or any part of a template:

.. code-block:: xml

   <doc>
   This template parses interface configurations from Cisco IOS devices.
   
   It extracts:
   - Interface names
   - IP addresses and masks
   - Descriptions
   </doc>

   <template name="interface_parser">
   <group name="interfaces">
   interface {{ interface }}
    ip address {{ ip }}/{{ mask }}
    description {{ description }}
   </group>
   </template>

Multiple Doc Tags
-----------------

Multiple doc tags can be used throughout a template:

.. code-block:: xml

   <doc>
   Main template documentation
   </doc>

   <template name="parser">
   <doc>
   This group parses interface configurations
   </doc>
   <group name="interfaces">
   interface {{ interface }}
   </group>

   <doc>
   This group parses VLAN configurations
   </doc>
   <group name="vlans">
   vlan {{ vlan }}
   </group>
   </template>

Accessing Documentation
-----------------------

The ``<doc>`` text is kept in the compiled template (and in a saved template),
but the public API has no accessor for it. It doesn't affect parsing or
results.
