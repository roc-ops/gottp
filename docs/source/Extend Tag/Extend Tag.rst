Extend Tag
==========

Extend tag helps to extend template with other templates to facilitate re-use of templates. This allows you to include groups, inputs, outputs, variables, lookups, and macros from other templates.

Extend Attributes
-----------------

.. list-table:: Extend attributes
   :widths: 15 85
   :header-rows: 1

   * - Attribute
     - Description
   * - ``template``
     - Path to template file to extend from
   * - ``groups``
     - Comma-separated list of group names to include
   * - ``inputs``
     - Comma-separated list of input names to include
   * - ``outputs``
     - Comma-separated list of output names to include
   * - ``vars``
     - Comma-separated list of variable names to include
   * - ``lookups``
     - Comma-separated list of lookup names to include
   * - ``macro``
     - Comma-separated list of macro names to include

template
--------

``template="/path/to/template.ttp"``

Path to template file to extend from. This is a required attribute.

**Example:**

.. code-block:: xml

   <extend template="/path/to/base_template.ttp">
   </extend>

Selective Extension
-------------------

These attributes include only some elements of the extended template. gottp
applies the ``groups``, ``inputs``, ``outputs`` and ``lookups`` filters, and loads the
extended file's ``<vars>`` (Python literals or ``load="yaml"``). Not yet
(`#93 <https://github.com/roc-ops/gottp/issues/93>`_): a named
``<vars name="...">`` tag in the extended file doesn't reach the result, and
the ``vars`` filter keeps variables by their own name: gottp's ``vars="x"``
keeps the unnamed ``<vars>`` variable ``x``, where TTP's keeps only the
``<vars name="x">`` tags. An ``<extend>`` inside
a ``<group>`` is ignored (`#74 <https://github.com/roc-ops/gottp/issues/74>`_).

**Include Specific Groups:**

.. code-block:: xml

   <extend template="/path/to/base_template.ttp" groups="interfaces, vlans">
   </extend>

**Include Specific Inputs:**

.. code-block:: xml

   <extend template="/path/to/base_template.ttp" inputs="config1, config2">
   </extend>

**Include Multiple Elements:**

.. code-block:: xml

   <extend template="/path/to/base_template.ttp" 
           groups="interfaces" 
           inputs="config1" 
           vars="defaults" 
           lookups="ip_table">
   </extend>

**Run a Macro on the Template Text:**

In Python TTP, ``macro`` names one macro, which gets the extended template's text before it loads and returns the text to use. gottp reads the attribute but doesn't run the macro yet (`#202 <https://github.com/roc-ops/gottp/issues/202>`_).

.. code-block:: xml

   <macro>
   def rename(text):
       return text.replace('name="interfaces"', 'name="ports"')
   </macro>
   <extend template="/path/to/base_template.ttp" macro="rename">
   </extend>

Full Extension
--------------

If no specific elements are specified, all elements from the extended template are included:

.. code-block:: xml

   <extend template="/path/to/base_template.ttp">
   </extend>

Example
-------

**Base Template (base_template.ttp):**

.. code-block:: xml

   <vars>
   default_vrf = "default"
   </vars>

   <lookup name="ip_table" load="yaml">
   '10.0.0.1': 'host1'
   </lookup>

   <group name="interfaces">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

**Extended Template:**

.. code-block:: xml

   <template name="extended">
   <extend template="/path/to/base_template.ttp" groups="interfaces" vars="default_vrf">
   </extend>

   <group name="vlans">
   vlan {{ vlan }}
   </group>
   </template>

The extended template gets the ``interfaces`` group from the base template,
plus its own ``vlans`` group. In Python TTP, ``vars="default_vrf"`` picks only a
``<vars name="default_vrf">`` tag, so the base's unnamed ``<vars>`` isn't
loaded and ``default_vrf`` stays undefined. gottp's ``vars`` filter keeps
variables by their own name, so it keeps ``default_vrf`` (#93).

A base file wrapped in ``<template>`` becomes a child template in TTP. TTP
then parses only the child template, so the extended template's own ``vlans``
group gives nothing; gottp gives both groups.

Note: Extend functionality requires that the base template file is accessible at the specified path.

