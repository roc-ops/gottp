Extend Tag
==========

Extend tag helps to extend template with other templates to facilitate re-use of templates. The tags of the
extended template are loaded as if they were written in place of the ``<extend>`` tag, so their order counts as
it does in Python TTP: ``<vars>`` after the ``<extend>`` override the extended template's variables, and the
extended template's ``<vars>`` override those before it.

An ``<extend>`` can be inside a group, at any depth. There only the extended template's ``<group>`` and
``<extend>`` tags are loaded, as in Python TTP; its ``<vars>``, ``<input>``, ``<lookup>``, ``<output>`` and
``<macro>`` tags are ignored, with a warning (``GetWarnings()``), and of the filters only ``groups`` applies. An
extended template that is only text adds its text to the group's own text, before the group's first child tag.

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
     - Comma-separated list of ``<vars name="...">`` tag names to include
   * - ``lookups``
     - Comma-separated list of lookup names to include
   * - ``macro``
     - Name of a macro to run on the extended template's text before it loads

template
--------

``template="/path/to/template.ttp"``

Path to template file to extend from. This is a required attribute. As in Python TTP, a relative path is
relative to the working directory, not to the template's ``base_path``; a path that isn't a file there is looked
up in the directory the ``TTP_TEMPLATES_DIR`` environment variable names. Python TTP reads a
``ttp://path`` from the ttp_templates package, which gottp doesn't have: gottp looks for the path without
``ttp://`` in those two places. A path that names no file fails the compile. gottp in the browser (the editor's
WebAssembly build) can't read files, so an ``<extend>`` there fails the compile.

**Example:**

.. code-block:: xml

   <extend template="/path/to/base_template.ttp">
   </extend>

Selective Extension
-------------------

These attributes include only some elements of the extended template. Each filter keeps the tags of its kind
whose ``name`` it lists, and every tag of a kind without a filter is kept. ``groups`` also takes a group's index
among the extended template's groups, from 0. ``vars`` filters ``<vars>`` tags by their ``name``, as in Python
TTP: ``vars="x"`` keeps ``<vars name="x">`` and drops a ``<vars>`` tag without a name, so it doesn't pick a
single variable. A named ``<vars>`` tag that is kept is saved in the results under its name, as in the template
itself.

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

``macro`` names one macro, which gets the extended template's text before it loads and returns the text to
use, as in Python TTP. The macro comes from the template's own ``<macro>`` tags, before or after the
``<extend>``; a macro an extended template defines can't be used. A name that no macro block defines is
skipped, as in Python TTP, with a warning, and a macro that fails, or returns something other than text,
fails the compile. Python TTP also runs a macro added with ``add_function(..., scope="macro")``; a Go
macro given in ``CompileOptions.Functions.Macro`` or ``AddFunction(fn, "macro", name)`` takes a dict,
not the text, so an ``<extend macro=...>`` naming one fails the compile, saying so
(`#295 <https://github.com/roc-ops/gottp/issues/295>`_).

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
plus its own ``vlans`` group. ``vars="default_vrf"`` picks only a
``<vars name="default_vrf">`` tag, so the base's unnamed ``<vars>`` isn't
loaded and ``default_vrf`` stays undefined.

A base file wrapped in ``<template>`` becomes a child template in TTP. TTP
then parses only the child template, so the extended template's own ``vlans``
group gives nothing; gottp gives both groups (`#77 <https://github.com/roc-ops/gottp/issues/77>`_).

Extending inside a group
------------------------

**peers.ttp:**

.. code-block:: xml

   <group name="peers">
    neighbor {{ peer }} remote-as {{ asn }}
   </group>

**Template:**

.. code-block:: xml

   <group name="bgp">
   router bgp {{ asn }}
   <extend template="peers.ttp"/>
   </group>

``peers`` becomes a child group of ``bgp``.

Where gottp differs
-------------------

Python TTP drops some template content while it expands ``<extend>`` tags; gottp keeps it (see
`KNOWN_DIFFERENCES.md <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#extend-keeps-what-ttp-drops-deliberate>`__):

* the template lines after an ``<extend>`` tag, which TTP loses;
* an ``<extend>`` right after an ``<extend>`` that adds no tags (a text-only template, or a filter that keeps
  nothing), which TTP skips;
* the ``<vars>``, ``<input>``, ``<lookup>``, ``<output>`` and ``<macro>`` tags of a template that a top-level
  extended template extends, which TTP drops as if that ``<extend>`` were inside a group;
* an ``<extend>`` inside a ``<g>`` or ``<grp>`` group, which TTP fails on (it exits, reading the tag as a
  match variable line);
* a filtered or in-group ``<extend>`` of a template that itself extends a text-only template, which TTP fails on
  (``AttributeError``); gottp ignores the text, with a warning.

Note: Extend functionality requires that the base template file is accessible at the specified path.

