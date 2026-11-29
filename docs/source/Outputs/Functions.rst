Functions
=========

Output functions can be used to process results before formatting.

GoTTP supports the following output functions:

* **traverse** - Get data at a specific path in results tree
* **dict_to_list** - Transform dictionary to list of dictionaries
* **is_equal** - Compare results with expected structure
* **macro** - Pass the whole results through a macro function
* **functions** - Pipe-separated list of output functions

A formatter's name is not an output function: ``functions="json"`` warns at
compile time and is skipped, as in Python TTP, which logs an error. Use
``format="json"``.

Not supported: Python TTP's ``validate`` (cerberus), ``validate_yangson`` and
``deepdiff`` (`#80 <https://github.com/roc-ops/gottp/issues/80>`_). They
are skipped. ``functions="validate(...)"`` and the other ``functions=`` forms
warn at compile time; the attribute forms (``validate="x"``,
``deepdiff="..."``, ``validate_yangson="x"``) are skipped with no warning. For YANG validation use the group
``yang`` attribute; see :doc:`../YANG Validation`.

traverse
--------

``traverse("path")`` or ``traverse(path='dot.separated.path', strict=True)``

Walks the results tree to the given path and returns data at that location.

**Arguments:**

* **path** (string, required): Dot-separated path to traverse (e.g., ``'interfaces'`` or ``'interfaces.Loopback0'``)
* **strict** (bool, optional): in Python TTP, ``True`` (the default) raises ``KeyError`` when a path item is missing, and ``False`` gives ``{}``. gottp gives ``{}`` in both cases (``[{}]`` with the default ``per_input`` results).

**Argument Order:**

The function accepts arguments in multiple formats:

1. **Positional argument**: ``traverse('interfaces')`` - The first argument is treated as the path
2. **Keyword arguments**: ``traverse(path='interfaces', strict=True)`` - Explicit parameter names
3. **Mixed format** (gottp only; TTP raises ``KeyError``): ``traverse('path=interfaces', 'strict=True')`` - String arguments with parameter names

**Return Value:**

The function returns the data at the specified path. When traversing nested list structures (per_input format), the result is wrapped in a list to preserve the structure:

* Input: ``[{interfaces: [{interface: "Loopback0"}]}]``
* Traverse to ``'interfaces'``: Returns ``[{interface: "Loopback0"}]`` (wrapped in list)

**Examples:**

.. code-block:: xml

   <!-- Simple path traversal -->
   <output functions="traverse('interfaces')"/>

   <!-- Dot-separated path -->
   <output functions="traverse(path='interfaces.Loopback0')"/>

   <!-- With strict mode -->
   <output functions="traverse(path='interfaces', strict=False)"/>

   <!-- gottp only: in a function chain with the json formatter;
        TTP logs unknown output function "json" -->
   <output functions="traverse('interfaces') | json"/>

dict_to_list
------------

``dict_to_list="key_name='interface', path='dot.separated.path'"``

Transforms a dictionary to a list of dictionaries, adding the original key as a value.

**Example:**

.. code-block:: xml

   <output functions="dict_to_list(key_name='interface')"/>

is_equal
--------

``is_equal``

Compares the results with the output tag's body, as Python TTP does: any
non-empty value the body loads (a dict, or a yaml or json list; see
:doc:`index`, "Settings in the tag body"), else the body's text, for example
with ``load="text"``. When the results are a dict with
an ``_anonymous_`` key, that key's value is compared. The comparison is
Python's ``==``, so ``"1"`` doesn't equal ``1``. The result replaces the
results:

.. code-block:: python

   {"output_name": <the output's name, or None>,
    "output_description": <its description attribute, or "None">,
    "is_equal": True}

**Example:** a group-specific output that checks the group's results.

.. code-block:: xml

   <group name="interfaces" output="check">
   interface {{ interface }}
   </group>
   <output name="check" functions="is_equal" description="interfaces">
   interfaces = [{"interface": "Gi0/0"}, {"interface": "Gi0/1"}]
   </output>

macro
-----

``macro="func_name"`` or ``functions="macro('func_name')"``

Runs a macro defined in a ``<macro>`` tag (or a native Go macro) on the whole results, as Python TTP does:

* The macro gets the template's results: with ``results="per_input"`` (the default) a list with one item per input, with ``results="per_template"`` the combined result.
* Its return value replaces the results, including ``True`` and ``False``. If it returns ``None`` the results are kept, with any change the macro made to them in place.
* A macro name that isn't defined leaves the results unchanged. A macro that fails is a parse error.
* The ``macro`` attribute and the ``functions`` attribute run in the order they appear in the tag, before the formatter.
* It takes one macro name, as Python TTP's ``macro(data, macro_name)`` does, positional or as ``macro_name=``. ``macro=""``, ``macro="a, b"``, ``macro()``, ``macro('a', 'b')`` and any other keyword fail to compile, because Python TTP raises ``TypeError`` on them. To run several macros, chain them: ``functions="macro('a') | macro('b')"``.
* The name is read as written. A template variable with the same name doesn't replace it.
* A tuple the macro returns is a list in the results, as in Python TTP's JSON output.
* A native Go macro takes a map, so it runs only on results that are a map: ``per_template`` results of named groups. It is an error on a list, which is what ``per_input`` results are, and what ``per_template`` results are when the template has an anonymous group (a ``<group>`` without ``name``). Use a custom output function (``Functions.Output``) for a list.

**Example:**

.. code-block:: xml

   <macro>
   def add_flag(data):
       data.append({"flag": True})
       return data
   </macro>
   <group name="items">
   item {{ name }}
   </group>
   <output macro="add_flag"/>

With data ``item a`` / ``item b`` the result is ``[{"items": [{"name": "a"}, {"name": "b"}]}, {"flag": true}]``.

functions attribute
-------------------

``functions="function1('args') | function2('args')"``

Pipe-separated list of output functions to apply in order.

