Functions
=========

Group functions can be applied to group results to transform them or validate and filter match results.

Condition functions help to evaluate group results and return ``False`` or ``True``. If ``False`` is returned, group results will be discarded.

.. list-table:: Group functions
   :widths: 15 85
   :header-rows: 1

   * - Name
     - Description
   * - ``contains`` ✅
     - Check if group result contains match for at least one of given variables
   * - ``set`` ✅
     - ``set(source, target)``: set field ``target`` to the value of template variable ``source``, or to the text ``source`` when there is no such variable
   * - ``record`` ✅
     - ``record(source, target)``: save the record's ``source`` field as template variable ``target`` (default: ``source``)
   * - ``del`` ✅
     - Delete given keys from group results. ``delete`` is a gottp-only alias; use ``del`` in templates that must also work in TTP
   * - ``expand`` ✅
     - Expand match variable dot-separated name to dictionary
   * - ``itemize`` ✅
     - Produce list of items extracted out of group match results dictionary
   * - ``lookup`` ❌
     - Not supported (`#75 <https://github.com/roc-ops/gottp/issues/75>`_): skipped. The ``functions=``/``chain=`` form warns at compile time; the attribute form is skipped with no warning. Use the match variable ``lookup()`` instead
   * - ``str_to_unicode`` ❌
     - Not supported: skipped (Go strings are already Unicode). The ``functions=``/``chain=`` form warns at compile time; the attribute form is skipped with no warning.
   * - ``containsall`` ✅
     - Check if group result contains matches for all given variables
   * - ``exclude`` ✅
     - Invalidate group results if any of given keys present
   * - ``excludeall`` ✅
     - Invalidate group results if all given keys present
   * - ``equal`` ✅
     - Verify that key's value is equal to provided value
   * - ``to_int`` ✅
     - Convert given keys (all keys without arguments) to integer, as Python's ``int()``, or else to float (``"9200.0"`` is ``9200.0``; Unicode decimal digits count, so ``"١٢"`` is ``12``); a value neither reads as is kept. ``intlist=True`` converts each item of a list. ``nan`` and ``inf``, which TTP turns into floats, are kept as strings, as JSON has no such numbers; so is an integer wider than 64 bits
   * - ``contains_val`` ✅
     - Check if certain key contains certain value
   * - ``exclude_val`` ✅
     - Drop the record when a certain key equals a certain value (compared by type and value, as TTP's ``data[key] == value``)
   * - ``sformat`` ✅
     - Format provided string with match result and/or template variables
   * - ``items2dict`` ✅
     - Combine values of key_name and value_name keys in key-value pair
   * - ``to_ip`` ✅
     - Transform given values in IP address object
   * - ``cerberus`` ✅
     - Filter results using schema-based validation (Cerberus-compatible). A template variable named ``schema``, if there is one, is used instead of the one named, and the ``schema='x'`` keyword is ignored (`#195 <https://github.com/roc-ops/gottp/issues/195>`_)
   * - ``validate``
     - Add validation information to results without filtering. gottp adds ``_validation_valid_`` and ``_validation_errors_`` fields where TTP adds ``valid`` (or ``result=``), ``info=`` and ``errors=`` (`#259 <https://github.com/roc-ops/gottp/issues/259>`_). Same schema caveat (#195). As an attribute (``validate="..."``) it isn't applied (`#114 <https://github.com/roc-ops/gottp/issues/114>`_)
   * - ``macro`` ✅
     - Run the record through a macro; see :doc:`../Macro Tag/Macro Tag`
   * - ``void`` ✅
     - Discard the record

``functions=`` and ``chain=`` list group functions separated by ``|``. Group
function attributes, ``macro=``, ``void`` and ``functions=``/``chain=`` run in
the order they appear on the ``<group>`` tag, as in TTP, and the first one
that drops a record stops the rest. Missing variables are filled from
``default=`` and ``default()`` before any function runs.

contains
--------

``contains="variable1, variable2, variableN"``

Checks if group results contain match for at least one of the specified variables. If no variables are found, the whole group result is discarded.

**Example:**

.. code-block:: xml

   <group name="interfaces" functions="contains('ip')">
   interface {{ interface }}
    description {{ description }}
    ip address {{ ip }}/{{ mask }}
   </group>

set
---

``set="source, target"``

Sets field ``target`` to the value of the template variable ``source``. When
there is no variable named ``source``, the text ``source`` itself is the value.

**Example:**

.. code-block:: xml

   <vars>
   default_vrf = "default"
   </vars>

   <group name="interfaces" set="default_vrf, vrf">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

On ``interface Gi1`` this gives ``{"interface": "Gi1", "vrf": "default"}``, in
TTP and gottp. Note the order: the variable comes first. ``set('vrf',
'default_vrf')`` would set a field ``default_vrf`` to the text ``"vrf"``.

record
------

``record="source, target"``

Saves the record's ``source`` field as the template variable ``target``
(default: the same name). Records processed later can read it, for example with
``set()``. A field the record doesn't have records nothing.

**Example:**

.. code-block:: xml

   <group name="interfaces" record="interface, last_interface">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

del
---

``del="key1, key2"``

Deletes given keys from group results. gottp also accepts ``delete``, which
Python TTP doesn't know: it logs ``unknown group function`` for
``functions="delete('mask')"``, and the attribute form ``delete="mask"``
raises ``KeyError: 'delete'``.

**Example:**

.. code-block:: xml

   <group name="interfaces" del="mask">
   interface {{ interface }}
    ip address {{ ip }}/{{ mask }}
   </group>

expand
------

``expand="variable_name"``

Expands match variable dot-separated name to dictionary structure.

**Example:**

.. code-block:: xml

   <group name="x" expand="">
   ip {{ intf.ip }} {{ intf.mask }}
   </group>

``ip 1.1.1.1 24`` gives ``{"intf": {"ip": "1.1.1.1", "mask": "24"}}``.

itemize
-------

``itemize="key_name"``

Produces list of items extracted out of group match results dictionary.

**Example:**

.. code-block:: xml

   <group name="vlans" itemize="vlan">
   vlan {{ vlan }}
   </group>

``vlan 10`` / ``vlan 20`` gives ``{"vlans": ["10", "20"]}``.

lookup
------

Not supported in gottp (`#75 <https://github.com/roc-ops/gottp/issues/75>`_).
``functions="lookup(...)"`` compiles with a warning and is skipped; the
``lookup=`` attribute is skipped with no warning. No field is added. In Python TTP,
``lookup('ip', name='ip_table', add_field='hostname')`` adds ``hostname`` from
the table. Use the match variable function instead:
``{{ ip | lookup("ip_table", add_field="hostname") }}``.

Function Chaining
-----------------

Multiple functions are chained with ``|``:

.. code-block:: xml

   <group name="interfaces" functions="contains('ip') | record('interface', 'last_interface') | del('mask')">
   interface {{ interface }}
    ip address {{ ip }}/{{ mask }}
   </group>

Functions are executed in the order specified.

