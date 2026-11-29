Inputs
======

Input system is used to define various input data sources, help to retrieve data, prepare it and map to the groups for parsing.

Input tags (``<input>``, or the short names ``<i>`` and ``<in>``) can be defined within templates or data can be provided programmatically via the API.

Inline text
-----------

An ``<input>`` tag's text is input data when ``load="text"`` (TTP's default
is ``python``, so give ``load="text"`` explicitly):

.. code-block:: xml

   <input name="config" load="text">
   interface Loopback0
    ip address 192.168.0.1/24
   </input>

Data passed to ``Parse`` under the same name replaces the tag's text.

Loading files
-------------

In this release, gottp doesn't load files for an ``<input>`` tag. An input
whose ``url`` names a file or a directory loads nothing, and so does one whose
parameters (``url``, ``extensions``, ``filters``) are in a ``load="python"``,
``"yaml"`` or ``"json"`` body. Python TTP loads them
(`#246 <https://github.com/roc-ops/gottp/issues/246>`_,
`#94 <https://github.com/roc-ops/gottp/issues/94>`_). Read the files in Go and
pass their text to ``Parse`` instead.

Input Attributes
----------------

.. list-table:: Input attributes
   :widths: 15 85
   :header-rows: 1

   * - Attribute
     - Description
   * - ``name``
     - Identifies the input (default: ``Default_Input``)
   * - ``groups``
     - Comma-separated list of group(s) that should be used to parse input data
   * - ``load``
     - ``text`` makes the tag's text the input data
   * - ``url``, ``extensions``, ``filters``
     - Read but not used yet (#246, #94)
   * - ``functions``, ``macro``, ``extract_commands``
     - Input functions; see :doc:`Functions`

Programmatic Input
------------------

Inputs are usually passed to ``Parse``. ``Inputs`` maps a name to its text,
so each name holds one input. To add several inputs under one name, use the
Python-compatible API: ``AddInput`` with a name that was already added keeps
both inputs, as TTP does.

.. code-block:: go

   compiled, _ := gottp.CompileTemplate(template)
   result, _ := compiled.Parse(
       gottp.Inputs{
           "Default_Input": "interface Loopback0\n ip address 192.168.0.1/24",
           "config2": "interface Vlan100\n ip address 10.0.0.1/24",
       },
       nil,
       nil,
   )

Input Mapping to Groups
-----------------------

Groups can specify which inputs to parse using the ``input`` attribute:

.. code-block:: xml

   <input name="config1" load="text">...</input>
   <input name="config2" load="text">...</input>

   <group name="interfaces" input="config1">
   interface {{ interface }}
   </group>

   <group name="vlans" input="config2">
   vlan {{ vlan }}
   </group>

A group without an ``input`` attribute parses every input that no group names in its ``input``.

.. toctree::
   :maxdepth: 2

   Attributes
   Functions

