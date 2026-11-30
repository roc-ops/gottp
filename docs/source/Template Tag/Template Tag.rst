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

The prefix of the ``url`` paths of the template's ``<input>`` tags and of
the file paths its groups' ``input=`` names. As in Python TTP it is joined to
each path as text, so end it with ``/``: ``base_path="/data/"`` and
``url="r1.txt"`` read ``/data/r1.txt``, while ``base_path="/data"`` reads
``/datar1.txt``. A child ``<template>`` uses its parent's ``base_path``,
unless it sets a ``base_path`` of its own, as in Python TTP. See
:doc:`../Inputs/index`.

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

Child Templates
---------------

A ``<template>`` can hold child ``<template>`` tags, and a file can hold
several top-level ``<template>`` tags, which are read as the children of one
template. As in Python TTP, each child is a template of its own and has its
own results:

.. code-block:: xml

   <template>
   <template name="interfaces">
   <group name="interfaces">
   interface {{ interface }}
   </group>
   </template>

   <template>
   <group name="vlans">
   vlan {{ vlan }}
   </group>
   </template>
   </template>

With the data ``interface Gi1`` and ``vlan 10``, ``CompiledTemplate.Parse``
returns one item per child template, each that child's results (here one
item per input):

.. code-block:: json

   [[{"interfaces": {"interface": "Gi1"}}], [{"vlans": {"vlan": "10"}}]]

``NewParser().Result()`` gives the same list, as TTP's ``result()`` does.
``ParseOptions{Structure: "dictionary"}`` and ``NewParser().ResultDictionary()``
key the results by template name instead, as TTP's
``result(structure="dictionary")`` does. A child's name is its ``name``
attribute, or its index among the child templates when it has none:

.. code-block:: json

   {"interfaces": [{"interfaces": {"interface": "Gi1"}}], "1": [{"vlans": {"vlan": "10"}}]}

``CompiledTemplate.TemplateNames()`` lists the names in order. A template
without child templates is unchanged: ``Parse`` returns its results as they
are (``Structure: "list"`` wraps them in a one-item list, and
``"dictionary"`` keys them by the template's ``name``, ``_root_template_``
when it has none).

Each child template has its own ``<input>``, ``<vars>``, ``<lookup>``,
``<macro>`` and ``<output>`` tags, and its own ``results`` attribute. They
don't reach the other children:

* A child sees only its own ``<vars>`` and the variables passed to the parse
  (``Parse``'s ``vars``, ``ParseOptions.Vars``, ``AddVars``), not the top
  template's ``<vars>`` or another child's. ``set("name")`` and an
  output's ``condition=`` read those.
* A child's lookups and macros are its own; ``ParseOptions.Lookups`` and
  ``ParseOptions.Functions`` reach every child.
* An ``<output>`` in a child runs on that child's results only. Every child
  is parsed before any child's outputs run, as in TTP, so a ``deepdiff``
  output's ``template_before`` can name any child template to compare with:
  a later one's results before its outputs, an earlier one's after them.
* Data passed to ``Parse`` goes to every child template (with ``AddInput``,
  as in TTP, only when ``InputOptions.TemplateName`` is ``AllTemplates`` or
  the child's name);
  the top template's ``<input>`` tags' data doesn't, as in TTP. A child's
  ``<input>`` tags and its groups' ``input=`` route the data within that
  child only.

An ``<extend>`` of a template that is a named ``<template>`` adds it as a
child template, as in TTP.

The top template's own tags work differently from Python TTP, which ignores
them when there are child templates:

* With ``<group>`` tags of its own, the top template's own tags are parsed as
  a template of their own, with its own ``<input>``, ``<vars>``,
  ``<lookup>``, ``<macro>`` and ``<output>`` tags: the last item of the
  results, after every child's, named by the top template's ``name``. TTP
  drops these records. The children's results stay TTP's, in TTP's
  positions, and under ``Structure: "dictionary"`` the top template's never
  replace a child's of the same name. Without groups, its ``<input>``,
  ``<vars>``, ``<lookup>``, ``<macro>`` and ``<output>`` tags are ignored,
  as in TTP. ``GetWarnings`` says which applies.
* A child template's own child templates are part of that child, where TTP
  drops them.

See :doc:`../Differences from Python TTP`.
