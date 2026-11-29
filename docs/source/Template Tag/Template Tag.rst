Template Tag
============

The ``<template>`` tag wraps a template and sets its attributes. It is
optional: without it, the template's top-level groups are used as they are.

Template Attributes
-------------------

.. list-table:: Template attributes
   :widths: 15 85
   :header-rows: 1

   * - Attribute
     - Description
   * - ``name``
     - Template name for identification
   * - ``base_path``
     - Base path for relative file paths in inputs
   * - ``results``
     - Results formation mode: "per_input" or "per_template"
   * - ``pathchar``
     - Ignored by gottp (`#239 <https://github.com/roc-ops/gottp/issues/239>`_); paths always split on ``.``

name
----

``name="template_name"``

Template name for identification. Useful when multiple templates are defined in a single file.

**Example:**

.. code-block:: xml

   <template name="interface_parser">
   <group name="interfaces">
   interface {{ interface }}
   </group>
   </template>

base_path
---------

``base_path="/path/to/base"``

In Python TTP, the base for relative ``url`` paths of ``<input>`` tags. gottp
doesn't load files for ``<input>`` tags yet
(`#246 <https://github.com/roc-ops/gottp/issues/246>`_), so it has no effect.

results
-------

``results="per_input"`` or ``results="per_template"``

Controls how results are structured:

* ``per_input`` (default) - Results are organized per input, each input produces separate result entry
* ``per_template`` - All inputs are combined into a single result entry

With two inputs, ``a`` (``interface Gi1``) and ``b`` (``interface Gi2``), and
this group:

.. code-block:: xml

   <template results="per_input">
   <group name="interfaces">
   interface {{ interface }}
   </group>
   </template>

``CompiledTemplate.Parse`` returns a list with one item per input:

.. code-block:: json

   [{"interfaces": {"interface": "Gi1"}}, {"interfaces": {"interface": "Gi2"}}]

With ``results="per_template"``, ``Parse`` returns one dict for all inputs:

.. code-block:: json

   {"interfaces": [{"interface": "Gi1"}, {"interface": "Gi2"}]}

Python TTP's ``result()`` wraps each of these in a list, one item per
template, and so does ``NewParser().Result()``.

pathchar
--------

``pathchar="."``

In Python TTP, the character that separates path items in group names
(default ``.``). **gottp ignores it** and always splits on ``.``
(`#239 <https://github.com/roc-ops/gottp/issues/239>`_):

.. code-block:: xml

   <template pathchar="_">
   <group name="interfaces_{{ interface }}">
   interface {{ interface }}
   </group>
   </template>

TTP gives ``{"interfaces": {"Loopback0": {}}}``; gottp gives
``{"interfaces_Loopback0": {}}``.

Multiple Templates
------------------

Several ``<template>`` tags can be given in one file:

.. code-block:: xml

   <template name="template1">
   <group name="interfaces">
   interface {{ interface }}
   </group>
   </template>

   <template name="template2">
   <group name="vlans">
   vlan {{ vlan }}
   </group>
   </template>

In Python TTP each template is processed on its own and has its own result:
``[[{"interfaces": ...}], [{"vlans": ...}]]``. **gottp merges them into one
result**, ``[[{"interfaces": ..., "vlans": ...}]]``
(`#77 <https://github.com/roc-ops/gottp/issues/77>`_). Compile each template
separately if you need separate results.
