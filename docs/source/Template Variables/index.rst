Template Variables
==================

GoTTP supports definition of arbitrary variables using dedicated XML tags ``<v>``, ``<vars>``, or ``<variables>``. Within these tags variables can be defined in various formats and loaded using one of supported loaders. Variables can also be defined in external text files and loaded using ``include`` attribute.

Various values can be recorded in template variables before, during or after parsing. That additional data can be added to results, used for dynamic path constructions.

Variable Loaders
----------------

GoTTP supports the following variable loaders:

* **python** - Python-style variable definitions (default)
* **yaml** - YAML structured data
* **json** - JSON structured data
* **csv** - CSV formatted data
* **ini** - INI structured data

Examples
--------

**Python Format**

.. code-block:: xml

   <vars>
   hostname = "router1"
   default_vrf = "default"
   </vars>

Values are read as Python literals written on one line (plus multi-line dicts and lists). In a string, an escape Python doesn't know, such as ``\s`` or ``\d``, stays as written, ``\\`` becomes ``\``, and ``r"..."`` keeps every backslash. So ``"\s+\d+"``, ``"\\s+\\d+"`` and ``r"\s+\d+"`` are the same regex for ``re("NAME")`` and ``ignore("NAME")``.

Not supported, unlike Python TTP: triple-quoted strings or tuples spread over several lines, ``\N{...}`` escapes, ``b"..."`` bytes, expressions such as ``1 + 2``, and errors for invalid literals (TTP drops the whole ``<vars>`` block; gottp keeps the value as written).

A dict or list is read as a Python literal first, so ``{"a": "x\/y"}`` keeps ``x\/y`` as Python does. One that is JSON but not Python (``{"a": true, "b": null}``), and a bare ``true``, ``false``, ``null`` or ``none``, is read as JSON with a warning from ``GetWarnings()``: Python TTP fails to load such a block (gottp extension).

Several ``<vars>`` tags
-----------------------

Every ``<vars>`` tag, named or not, adds its variables to the template's variables, in template order, so a later tag's value for a name replaces an earlier one's, as in Python TTP.

``<vars name="...">`` results
-----------------------------

A ``<vars>`` tag with a ``name`` attribute also saves its variables in the results, at the path ``name`` gives, as Python TTP's ``save_vars`` does:

* Once per input, with the input's values: a getter's result (see :doc:`Getters`) and the total of a ``count(var=...)`` (see the ``count`` match function) are saved, and a later tag's value for the same name.
* Only for an input where some group matched, or gave a default record. An input no group matched gets no ``<vars>`` entry.
* Before the input's group records, the paths in sorted order, like a record: with ``results="per_template"`` the entries of several inputs at one path make a list, and a group that saves at the same path adds its records after them.
* The path can hold ``{{ variables }}``: the tag's own variables (which are then not saved) or any template variable, such as a getter. A path that can't be formed is skipped.
* A variable a getter left undefined (``gethostname`` on text without a prompt) is left out.

**YAML Format**

.. code-block:: xml

   <vars load="yaml">
   hostname: router1
   default_vrf: default
   </vars>

**JSON Format**

.. code-block:: xml

   <vars load="json">
   {
     "hostname": "router1",
     "default_vrf": "default"
   }
   </vars>

**CSV Format**

.. code-block:: xml

   <vars load="csv">
   key,value
   hostname,router1
   default_vrf,default
   </vars>

**INI Format**

.. code-block:: xml

   <vars load="ini">
   [defaults]
   hostname=router1
   default_vrf=default
   </vars>

**Include from File**

.. code-block:: xml

   <vars load="yaml" include="/path/to/variables.yaml">
   </vars>

Using Variables
---------------

Variables can be used in:

* Match variable functions (e.g., ``set``, ``record``)
* Group functions
* Dynamic path formation
* Macros (via ``_ttp_["vars"]``)

**Example:**

.. code-block:: xml

   <vars>
   default_vrf = "default"
   </vars>

   <group name="interfaces" functions="set('vrf', 'default_vrf')">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

.. toctree::
   :maxdepth: 2

   Attributes
   Getters

