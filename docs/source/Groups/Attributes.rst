Attributes
==========

Group attributes control group behavior and result formation.

.. list-table:: Group attributes
   :widths: 15 85
   :header-rows: 1

   * - Attribute
     - Description
   * - ``name``
     - Group name used for result path formation
   * - ``input``
     - Input name(s) to parse with this group
   * - ``output``
     - Output name(s) to use for this group's results
   * - ``method``
     - ``"group"`` (default) or ``"table"``
   * - ``functions``
     - ``|``-separated list of group functions to apply
   * - ``chain``
     - Reference to variable containing function chain
   * - ``macro``
     - Comma-separated list of macro function names
   * - ``void``
     - ``void=""``: the group's records are discarded
   * - ``default``
     - Default value for every variable of the group that a record lacks
   * - ``containsall``, ``contains``, ``exclude``, ``excludeall``, ``equal``, ``del``, ``set``, ``record``, ``to_int``, ``to_ip``, ``itemize``, ``expand``, ``items2dict``, ``contains_val``, ``exclude_val``, ``sformat``, ``cerberus``
     - Group functions given as attributes; see :doc:`Functions`
   * - ``validate``
     - Not applied as an attribute (`#114 <https://github.com/roc-ops/gottp/issues/114>`_). ``functions="validate(...)"`` runs, but adds different fields from TTP's (`#259 <https://github.com/roc-ops/gottp/issues/259>`_)
   * - ``lookup``
     - Group function ``lookup``: adds a value from a lookup table to the record; see :doc:`../Lookup Tables/Lookup Tables`
   * - ``yang``
     - gottp only: YANG path to validate the group's records against; see :doc:`../YANG Validation`
   * - ``keys``
     - gottp only: comma-separated key field names, returned in ``ParseResult.KeyFields``

A group function given as an attribute is called with the attribute as its arguments, as in Python TTP. The options (``name``, ``input``, ``output``, ``method``, ``default``, ``chain``, ``functions``) are read in any case (``Name=``), but a group function only in lower case. Any other attribute, such as ``Contains=``, ``Void=`` or a typo, is called as a group function of that name, as in TTP, so the parse fails with ``KeyError: 'Contains'`` when the group saves a record; the template compiles with a warning naming it. A custom group function of that name (``CompileOptions.Functions`` or ``ParseOptions.Functions``) runs instead, and gottp's own ``yang`` and ``keys`` (and ``delete``) are read as above. An empty attribute is a call without arguments: ``contains=""`` and ``excludeall=""`` drop every record, ``containsall=""``, ``exclude=""``, ``del=""``, ``to_int=""`` and ``expand=""`` keep it, and a function with required arguments (``set=""``, ``record=""``, ``sformat=""``, ``equal=""``, ``items2dict=""``, ``to_ip=""``, ``contains_val=""``, ``exclude_val=""``, ``itemize=""``) fails the parse with Python's ``TypeError`` when it runs on a record.

Default record
--------------

A group none of whose start lines matched an input gives one record anyway when it has a ``default=`` attribute or a ``default()`` variable on its start line. The record holds the group's defaults and runs the group's functions and macros like any other record, so ``to_int`` converts it, a macro changes it, and ``contains`` or a macro returning ``False`` drops it, as in Python TTP. A group whose start line matched gives no default record, even if its functions dropped every record.

name
----

``name="group_name"``

Group name is used to form the result path. It can contain dynamic parts using match variables: ``{{ variable }}``.

A child group without ``name`` saves its records as records of their own at its parent's path. A child group's ``name=""`` is the key ``""``, as in TTP: its records go under ``""`` in the parent's record (``{"p": {"i": "a", "": {"d": "x"}}}``). A top group's ``name=""`` is anonymous, like a top group without ``name``.

**Examples:**

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
   </group>

   <group name="interfaces.{{ interface }}">
   interface {{ interface }}
   </group>

input
-----

``input="input_name1, input_name2"``

Specifies which input(s) should be parsed by this group. An input named by any group's ``input=`` is parsed by those groups only; groups without ``input=`` parse every other input (as the input's ``groups=`` allows). An empty ``input=""`` names no input, so the group parses nothing. Only top-level groups read this attribute; a child group's ``input=`` is ignored. A name that is no ``<input>`` tag of the group's template is read as a path, as in TTP: a file, or each file in a directory, relative to the working directory after the template's ``base_path`` (see :doc:`../Inputs/index`). Routing applies within each ``<template>``: in a template with child ``<template>`` tags, a group's ``input=`` takes the input from the other groups of its own child template only, as in TTP, where each child template is a template of its own.

**Example:**

.. code-block:: xml

   <input name="config1" load="text">...</input>
   <input name="config2" load="text">...</input>

   <group name="interfaces" input="config1">
   interface {{ interface }}
   </group>

output
------

``output="output_name1, output_name2"``

Runs the named outputs on this group's results only, as Python TTP does. The
outputs run in the order given, each on what the one before returned, once
per input the group matched. An output a group names is no longer one of the
template's outputs: it doesn't run on the template's results. A name that no
``<output>`` has is ignored, and ``output=`` is read on top groups only.

The group's results are kept apart from the others, and what its outputs
return is added to the input's result as an item of its own. The input's
result becomes a list: the other groups' results first (when there are any),
then one item per group with outputs that matched, in template order:

.. code-block:: xml

   <template>
   <group name="a" output="o">
   i {{ n }}
   </group>
   <group name="b">
   j {{ m }}
   </group>
   <output name="o" format="json"/>
   </template>

For the data ``i 1`` and ``j 2``, ``Result()`` is
``[[[{"b": {"m": "2"}}, "{\n    \"a\": {\n        \"n\": \"1\"\n    }\n}"]]]``.
The template's other outputs then run on that result.

With ``results="per_template"`` and several inputs, gottp keeps every input's
other results in the first item and adds the group items of every input after
it. Python TTP adds the later inputs' records to the last group item instead.

method
------

``method="table"`` or ``method="group"`` (default)

Controls how group patterns are treated:

* ``group`` (default): the first line (and any ``_start_`` line) starts a record; the other lines add to it.
* ``table``: every line is a start line, so each matched data line is its own record. This suits tables where each line stands alone.

**Example:**

.. code-block:: xml

   <group name="interfaces" method="table">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

On ``interface Gi1`` / `` ip address 1.1.1.1`` this gives two records,
``[{"interface": "Gi1"}, {"ip": "1.1.1.1"}]``, in TTP and gottp.

functions
---------

``functions="contains('ip') | set('vrf', 'default')"``

Group functions to apply to group results, separated by ``|`` as in Python TTP. A ``|`` inside a quoted argument also splits the chain (gottp warns); put such an argument in ``<vars>`` and pass the variable's name instead.

**Example:**

.. code-block:: xml

   <group name="interfaces" functions="contains('ip') | record('interface', 'last_interface')">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

chain
-----

``chain="variable_name"``

Reference to a variable containing a function chain string.

void
----

``void=""``

``void=""`` discards the group's records. Python TTP raises ``TypeError`` for
any other value; gottp also accepts ``true``, ``True`` and ``TRUE``, and
ignores any other value (so ``void="False"`` keeps the records). A void child
group still takes the lines it matches away from its sibling groups. Other
top-level groups are not affected: they still match the same lines.

**Example:**

.. code-block:: xml

   <group name="ignored" void="">
   ! {{ comment }}
   </group>

