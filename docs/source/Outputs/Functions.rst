Functions
=========

Output functions can be used to process results before formatting.

GoTTP supports the following output functions:

* **traverse** - Get data at a specific path in results tree
* **dict_to_list** - Transform dictionary to list of dictionaries
* **is_equal** - Compare results with expected structure
* **macro** - Pass the whole results through a macro function
* **deepdiff** - Compare the results with other results or a template variable
* **validate** - Validate the results with Cerberus (see `validate`_)
* **functions** - Pipe-separated list of output functions

Each function can also be written as an attribute of the ``<output>`` tag,
whose value is the function's arguments, as in Python TTP:
``<output traverse="interfaces"/>`` is ``<output
functions="traverse('interfaces')"/>``. The function attributes and the
``functions`` attribute run in the order the tag writes them, then the ones
in the tag's body in body order, before the formatter. Templates for
``results="per_input"`` (the default) get a list with one item per input, so
``traverse`` and ``dict_to_list`` keep that list level. Output functions get
their arguments as written, as in TTP: ``traverse('x')`` is the key ``x``
even when a template variable is named ``x``, and a custom output function
gets ``'x'`` too.

The arguments of ``traverse``, ``dict_to_list`` and ``is_equal`` are bound
as TTP's functions bind them, so an argument they don't take, such as
``traverse('x', True, 3)``, ``dict_to_list(bogus=1)`` or ``is_equal('a')``,
fails the parse with Python's ``TypeError`` text, as in TTP. A custom output
function of the same name (``Functions.Output``) replaces the built-in and
takes whatever it is given.

A custom output function can be written as a setting too, as in Python TTP:
with a custom ``myfn``, ``<output myfn="'x'"/>`` (or ``myfn = "x"`` in the
tag's body) runs ``myfn('x')`` in its place among the function settings.
This works for functions from ``CompileOptions`` and from ``ParseOptions``;
without the function, the setting is an ordinary one. The settings TTP reads
itself (``name``, ``returner``, ``filename``, ``format_attributes``,
``path``, ``headers``, ``condition``, ``format`` and ``load``) never run a
function.

A formatter's name is not an output function: ``functions="json"`` warns at
compile time and is skipped, as in Python TTP, which logs an error. Use
``format="json"``.

Not supported:

* ``validate_yangson`` isn't ported
  (`#276 <https://github.com/roc-ops/gottp/issues/276>`_): the template
  compiles with a warning and the parse fails, in the attribute form and in
  ``functions=``. For YANG validation use the group ``yang`` attribute; see
  :doc:`../YANG Validation`.

traverse
--------

``traverse="path"``, ``traverse(path='dot.separated.path', strict=True)``

Returns the data at ``path``, as Python TTP's ``traverse`` does: a dict is
walked along the path, a list is traversed item by item, and anything else is
returned as it is.

**Arguments:**

* **path** (required): a dot-separated path (``'interfaces'``,
  ``'interfaces.Loopback0'``), or a list of keys. In the attribute form a
  bare word is a string (``traverse="interfaces"``); quote a dotted path
  (``traverse="'a.b'"``), as Python TTP reads the value as Python.
* **strict** (default ``True``): a key that isn't there fails the parse, as
  TTP raises ``KeyError``. With ``strict=False`` it gives ``{}``. It is
  Python's truth value of what is written: ``False``, ``0`` and ``None``
  are false, but a quoted ``'False'`` is a non-empty string, so it is true,
  as in TTP.

Both can be passed positionally, ``traverse('interfaces', False)``. A
string is always the path: ``traverse('path=interfaces')`` is the key
``path=interfaces``. A path that is neither a string nor a list
(``traverse="1"``) fails the parse with TTP's ``TypeError`` once the
traversal reaches a dict.

A value Python TTP can't evaluate as call arguments, such as
``traverse="a b"``, ``traverse="a.b"`` or ``traverse=";"``, fails the
compile, as TTP exits when it reads it; quote it to pass it as text. This
holds for every output function written as an attribute
(`#297 <https://github.com/roc-ops/gottp/issues/297>`_).

A path through a value that isn't a dict, such as a list in the middle of the
path, fails the parse, as in TTP.

**Return value:** the template's results are a list, one item per input
with ``results="per_input"`` (the default), so traversing keeps that level.
With two interfaces in one input:

.. code-block:: xml

   <group name="x">
   interface {{ intf }}
    ip {{ ip }}
   </group>
   <output traverse="x"/>

``Result()`` is ``[[[{"intf": "Lo0", "ip": "1.1.1.1"}, {"intf": "Lo1", "ip": "2.2.2.2"}]]]``,
and ``Parse`` returns ``[[{"intf": "Lo0", ...}, {"intf": "Lo1", ...}]]``.
With ``results="per_template"`` the results are a list holding the combined
result, so ``Result()`` is ``[[...]]``.

**Examples:**

.. code-block:: xml

   <output traverse="interfaces"/>
   <output functions="traverse(path='interfaces.Loopback0')"/>
   <output traverse="path='interfaces', strict=False"/>

   <!-- the formatter gets the traversed data -->
   <output traverse="interfaces" format="csv"/>

deepdiff
--------

``deepdiff="input_before, input_after, template_before, mode='bulk', add_field=False, var_before, **kwargs"``

Compares two result structures with DeepDiff, as Python TTP's ``deepdiff``
function does, and returns the comparison, or the results with the
comparison added.

* ``input_before`` - name of the input whose results are the data before
  (``results="per_input"`` only).
* ``input_after`` - name of the input whose results are the data after; by
  default, all the results. It needs ``input_before``.
* ``var_before`` - name of a template variable that holds the data before.
* ``template_before`` - name of a child template, or of a template of the
  Python-style API, whose results are the data before. As in TTP, every
  template is parsed before any template's outputs run, so it can name a
  later template (compared before its outputs), an earlier one (after its
  outputs) or the output's own template
  (`#303 <https://github.com/roc-ops/gottp/issues/303>`_).
* ``mode`` - ``bulk`` (the default) compares the two structures;
  ``iterate`` compares the first item of the data before with each item of
  the data after, and gives a list of comparisons.
* ``add_field`` - if set, the comparison is added to the results under this
  key (appended as ``{add_field: comparison}`` when the results are a list)
  instead of replacing them.
* ``kwargs`` - DeepDiff arguments: ``ignore_order``, ``verbose_level``
  (0, 1 or 2), ``threshold_to_diff_deeper``, ``cutoff_distance_for_pairs``,
  ``cutoff_intersection_for_pairs``, ``max_passes`` and ``view="text"``.
  Any other DeepDiff argument fails the parse, unless it has its default
  value.

The comparison holds the results' own dicts, as DeepDiff's report does, so
an output function after ``deepdiff`` that changes the results in place
(``dict_to_list``) changes them in the comparison too
(`#286 <https://github.com/roc-ops/gottp/issues/286>`_).

The output is DeepDiff 8.6's text view: ``values_changed``,
``type_changes``, ``dictionary_item_added``, ``dictionary_item_removed``,
``iterable_item_added``, ``iterable_item_removed`` and (with
``verbose_level=2``) ``iterable_item_moved``, keyed by paths such as
``root[0]['interfaces'][1]['ip']``. gottp ports DeepDiff's algorithm,
including its list diff (difflib) and, with ``ignore_order``, its pairing of
changed items, and is tested against DeepDiff 8.6.2 on thousands of
generated comparisons. Two things differ in form, because a Go result
can't hold them:

* ``old_type`` and ``new_type`` are strings, the text Python prints for the
  type, such as ``"<class 'int'>"``.
* With ``verbose_level`` 0 or 1, ``dictionary_item_added`` and
  ``dictionary_item_removed`` are lists of paths. gottp's dicts keep no
  insertion order, so DeepDiff's walk visits a dict's keys in sorted order.
  When several keys of one dict are added or removed, their paths come in
  that order, where DeepDiff lists them in the dict's insertion order. That
  is the order TTP's results added the keys, which isn't always the order of
  the input's lines (a later line can fill a key of an earlier match, and
  ``set``, ``default`` and group functions add keys too), so neither order
  can be read as line order.

Where Python TTP logs an error and returns the results unchanged
(``input_before`` with ``results="per_template"``, an unknown ``mode``),
gottp fails the parse, so a missing comparison isn't silent.

**Example:**

.. code-block:: xml

   <input name="before" load="text">
   interface Gi1
    description Foo
   </input>

   <input name="after" load="text">
   interface Gi1
    description Bar
   </input>

   <group name="interfaces*">
   interface {{ interface }}
    description {{ description }}
   </group>

   <output deepdiff="input_before='before', input_after='after', add_field='difference'"/>

Result::

    [
        [
            {"interfaces": [{"description": "Foo", "interface": "Gi1"}]},
            {"interfaces": [{"description": "Bar", "interface": "Gi1"}]},
            {
                "difference": {
                    "values_changed": {
                        "root[0]['interfaces'][0]['description']": {
                            "new_value": "Bar",
                            "old_value": "Foo"
                        }
                    }
                }
            }
        ]
    ]

dict_to_list
------------

``dict_to_list="key_name='interface', path='dot.separated.path'"``,
``dict_to_list(key_name='key', path=None, strict=False)``

Turns a dict of dicts into the list of its values, with each key added under
``key_name``, as Python TTP's ``dict_to_list`` does:

* With ``path``, the data is traversed first (see ``traverse``; ``strict``
  defaults to ``False`` here, so a missing key gives ``[]``).
* A list is turned item by item, so the results keep their list levels.
* A dict with a value that isn't a dict is returned unchanged, and anything
  that is neither a dict nor a list gives ``[]``. So without ``path``,
  results such as ``[[{"x": [...]}]]`` stay as they are.
* The arguments can be positional, in that order: ``dict_to_list('k', 'x')``.
* As in TTP, ``key_name`` is added to the values in place.
* The list follows the dict's keys in sorted order; TTP keeps the dict's
  insertion order (`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#output-dict_to_list-275>`__).

**Example:**

.. code-block:: xml

   <group name="x.{{ intf }}">
   interface {{ intf }}
    ip {{ ip }}
   </group>
   <output dict_to_list="key_name='k', path='x'"/>

``Result()`` is ``[[[{"ip": "1.1.1.1", "k": "Lo0"}, {"ip": "2.2.2.2", "k": "Lo1"}]]]``.

is_equal
--------

``functions="is_equal"`` or ``is_equal=""``

It takes no arguments: ``is_equal="x"`` fails the parse, as TTP raises
``TypeError``. It compares the results with the output tag's body, as Python TTP does: any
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
* The ``macro`` attribute, the other function attributes and the ``functions`` attribute run in the order they appear in the tag, before the formatter.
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

validate
--------

``validate="schema, result='valid', info='', errors='', allow_unknown=True"``

Validates the results with Cerberus against the schema in the template
variable ``schema`` names, as Python TTP does (gottp ports Cerberus 1.3.8;
see :doc:`../Groups/Functions` for the rules), and returns, in place of the
results, ``{result: True|False, "info": info, errors: Cerberus's errors}``:

* for one dict of results (``results="per_template"``), one such dict;
* for a list (``results="per_input"``, the default), one for each input's
  results that is a dict; other items are dropped;
* for anything else, ``None``, as TTP's function returns nothing then.

``info`` is formatted with the results and the template's variables (as
``sformat``), and kept as written when that fails. A ``schema`` that names
no variable, or an empty one, returns the results as they are. A schema
Cerberus rejects fails the compile, and so does one gottp can't run as
Cerberus does (a ``regex`` beyond gottp's regex engine; see
:doc:`../Groups/Functions`).

.. code-block:: xml

   <template results="per_template">
   <vars>
   ntp_schema = {
       "ntp_peers": {
           'type': 'list',
           'schema': {
               'type': 'dict',
               'schema': {'peer': {'type': 'string', 'allowed': ['1.2.3.4', '1.2.3.5']}}
           }
       }
   }
   </vars>

   <group name="ntp_peers*">
   ntp peer {{ peer }}
   </group>

   <output validate="ntp_schema, info='NTP peers valid', errors='errors'"/>
   </template>

With the peers ``1.2.3.4`` and ``3.3.3.3`` this gives ``[{"valid": false,
"info": "NTP peers valid", "errors": {"ntp_peers": [{"1": [{"peer":
["unallowed value 3.3.3.3"]}]}]}}]``.
