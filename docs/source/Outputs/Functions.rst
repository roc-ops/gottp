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
* **validate_yangson** - Validate the results against YANG modules, as
  Python TTP does with yangson (see `validate_yangson`_)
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
  ``dictionary_item_removed`` are lists of paths. DeepDiff's walk visits a
  dict's keys in the order TTP's results added them (#414), which isn't
  always the order of the input's lines (a later line's new keys come
  before the record's, and ``set``, ``default`` and group functions add
  keys too), so it can't be read as line order; the report's dicts have
  DeepDiff's key order.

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
* A dict with a value that isn't a dict is returned unchanged, after
  ``key_name`` was added to the values before that value, as in TTP; anything
  that is neither a dict nor a list gives ``[]``. So without ``path``,
  results such as ``[[{"x": [...]}]]`` stay as they are.
* The arguments can be positional, in that order: ``dict_to_list('k', 'x')``.
* As in TTP, ``key_name`` is added to the values in place.
* The list follows the dict's key order, TTP's insertion order (#414; sorted
  for a dict whose order gottp doesn't know, `details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#dict-key-order-414>`__).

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

validate_yangson
----------------

``validate_yangson="yang_mod_dir, yang_mod_lib=None, validation_scope='all', content_type='all', to_xml=False, metadata=True"``

Validates the results against YANG modules as Python TTP does with the
yangson library (1.6.7). gottp runs no Python: it ports yangson's checks
onto its own YANG engine (the one behind the group ``yang`` attribute, see
:doc:`../YANG Validation`). Where it can decide what yangson does, its
verdict and the error text it reports are yangson's; where it can't, the
parse fails (see below).

**The data model.** The YANG library (RFC 7895
``ietf-yang-library:modules-state`` JSON, the only form yangson 1.6.7 reads)
is, in this order:

* the output tag's text, with ``load="text"``;
* the file ``yang_mod_lib`` names;
* made from every ``.yang`` file in ``yang_mod_dir``, as TTP's
  ``_make_library`` makes it: each module at its first revision, with every
  feature it and its submodules define, implemented unless it has no data
  nodes, augments or identities at its top (then it is import-only).

The modules are read from ``yang_mod_dir``, as ``NAME@REVISION.yang`` or
``NAME.yang``. A library or module yangson can't load (a missing file, an
RFC 8525 ``yang-library``, a module the library doesn't list but another
imports) gives TTP's result for it: ``"comment"`` is ``Failed to instantiate
DataModel, check YANG library and path to YANG modules.``, ``"exception"``
the error, ``"success"`` is ``False`` and ``"valid"`` is ``{}``; with
``metadata=False``, ``False``.

The module files are read as yangson reads them: as UTF-8 (a file that
isn't fails with ``UnicodeDecodeError``), with yangson's parser, so a
double-quoted string keeps its line breaks and indentation and an escape
other than ``\n``, ``\t``, ``\"`` and ``\\`` fails to load
(``InvalidArgument``). A ``pattern`` is compiled as yangson compiles it
(elementpath's translation to Python's ``re``): an escape outside a
character class has Python's meaning (``\w`` is a letter, a digit or
``_``, ``\s`` is any Unicode whitespace), one inside a class XSD's; class
subtraction, ``\i``, ``\c`` and ``\p{IsBlock}`` work, and a pattern
elementpath rejects fails to load (``InvalidArgument``).

**The validation.** Each item of the results (one per input with
``results="per_input"``, the default) is an RFC 7951 JSON instance: the top
names are qualified with their module (``"ietf-interfaces:interfaces"``),
lists and leaf-lists are lists, ``int64``, ``uint64`` and ``decimal64``
values are strings, an ``empty`` leaf is ``[None]``. A ``per_template``
result (a dict) is validated as it is; any other value isn't validated.
yangson's checks apply: unknown members, value types, ``pattern``,
``length`` and ``range``, enumerations, bits and identities, mandatory nodes
and choices, ``when``, ``must``, list keys, ``unique``, ``min-elements`` and
``max-elements``, repeated leaf-list values, leafref targets, and content
types. ``validation_scope`` is ``all``, ``syntax`` (types and the schema) or
``semantics`` (``must``, keys, ``unique``, counts and leafref targets);
``content_type`` is ``all``, ``config`` or ``nonconfig``. Any other value
makes each item invalid with ``UnboundLocalError``, as in TTP.

**The result.** With ``metadata=True`` (the default) the output returns
``{"result": results, "exception": {index: text}, "valid": {index: bool},
"comment": ""}``, ``index`` being the item's (``"0"``, ``"1"``, ...); for a
``per_template`` dict, ``"valid"`` is the bool and ``"exception"`` the text.
``text`` is the exception yangson raised, as the last line of the traceback
TTP's result holds: ``yangson.exceptions.SchemaError:
{/t:devices/device[name="r1"]} missing-data: expected 'mtu'``. With
``to_xml=True``, ``"result"`` holds each valid item's XML encoding (yangson's
``to_xml``) in place of the results. With ``metadata=False`` the output
returns ``"result"`` when every item is valid, and ``False`` otherwise.

Where gottp can't decide what yangson does, the parse fails with an error
that starts ``output function validate_yangson failed: gottp can't decide
what yangson does here:`` and names the construct, rather than return a
verdict that may differ from yangson's
(`#397 <https://github.com/roc-ops/gottp/issues/397>`_):

* when an item has it: an XPath expression (a ``when``, ``must``, leafref or
  ``unique`` path) that makes yangson raise a Python exception (``'a' < 1``),
  or that reads the first node of a node-set, or picks one by position, where
  the node-set mixes members of several names of an object whose member order
  gottp doesn't know (one the parse didn't record: a dict a custom function
  made, say; see `#414 <https://github.com/roc-ops/gottp/issues/414>`_). A
  ``when`` counts when an item has an object
  the node may be a member of, even without the node, as yangson evaluates
  them all; metadata annotations in a data model that
  defines ``md:annotation``; and, with ``to_xml=True``, two ``anydata``
  values yangson fails to encode in two different ways, in an item with an
  object whose member order gottp doesn't know;
* when an item has a value of the node: an ``instance-identifier``, a
  decimal64 ``NaN``, and a ``pattern`` Go's regular expressions can't
  express (a repeat over 1000), and an ``anydata`` value nested more than
  100 deep;
* when the data model loads: a ``deviation`` gottp can't apply exactly
  as yangson does (below); an XPath expression yangson's
  parser rejects, or with an undeclared prefix, and a refine yangson fails to
  load (``presence`` on a leaf), where yangson's DataModel raises;
  a YANG library that lists one module at two revisions; a ``pattern``
  whose translation Python's ``re`` may reject (``\q``, ``a{3,2}``,
  ``(?:a)``), where yangson's DataModel fails or may; statements or schema
  nodes nested more than 100 deep, or a module whose nesting,
  ``+``-joined strings and escapes take yangson's recursive parser more
  than 600 calls deep, where yangson raises ``RecursionError`` near
  Python's recursion limit; a gottp built with a Go whose Unicode tables
  aren't version 15.0.0 (Python 3.12's), which gottp's port of Python's
  Unicode handling was checked against; and modules goyang (which gottp loads them with) rejects where yangson
  may not, such as a derived type whose ``range`` or ``length`` is wider
  than its base's, or a ``choice`` directly inside a ``choice``.

**Deviations** (`#634 <https://github.com/roc-ops/gottp/issues/634>`_).
The deviations of the implemented modules apply as yangson applies them
(RFC 7950 7.20.3): ``not-supported``, and ``add``, ``replace`` and
``delete`` of ``config``, ``mandatory``, ``min-elements``,
``max-elements``, ``default``, ``units`` and ``must``, and ``replace`` of
``type``. gottp refuses, as above, a deviation where yangson and RFC 7950
disagree or gottp can't follow yangson: in a module the YANG library lists
import-only (yangson ignores it) or in a submodule; a ``delete`` whose
argument isn't the node's (a ``must`` written without prefixes in another
module than the node's, which yangson doesn't match); ``replace`` of a
``must``, of a leaf-list's defaults with several, or of ``config false``
with ``config true``; a deviated ``unique``; a ``type`` that is added or
deleted, replaced twice, or replaced with one that is or holds an
enumeration, bits, identityref, leafref or instance-identifier; a property
the node can't have (``mandatory`` on a container); a target in an rpc or
notification; and the deviations goyang rejects (a target that isn't
there). An ``oc-ext:posix-pattern`` is an extension yangson ignores: the
type's ``pattern`` is checked.

The ``Sandbox`` option refuses ``validate_yangson``, which reads files, and
the browser (js/wasm) build, which has no filesystem, fails the parse with
it.

**Differences from Python TTP:**

* ``"exception"`` holds the last line of TTP's traceback, not the whole
  traceback (whose other lines name TTP's and yangson's source files).
* An object's members are checked, read by XPath, and written by
  ``to_xml``, in the order TTP's results inserted them, as yangson takes them
  (`#414 <https://github.com/roc-ops/gottp/issues/414>`_). A dict whose order
  the parse didn't record (one a custom function made) has its members in the
  order of their names: with several errors in it gottp may report another
  one than TTP, and ``to_xml``'s elements may come in another order (XPath
  and ``anydata`` cases that depend on it can't be decided, above).
* TTP keeps the modules its library generation read in module-level
  variables, so a later ``validate_yangson`` in the same Python process also
  lists the modules of earlier calls' directories; gottp reads each
  directory afresh.

**Example:**

.. code-block:: xml

   <group name="t:devices.device*">
   device {{ name }}
    mtu {{ mtu | to_int }}
   </group>
   <output validate_yangson="yang_mod_dir='yang', metadata=True"/>

With ``yang/t.yang`` defining ``container devices { list device { key name;
leaf name { type string; } leaf mtu { type uint16 { range "68..9216"; } } }
}`` in module ``t`` and the data ``device r1`` / `` mtu 1500``, the result
is ``[{"result": [{"t:devices": {"device": [{"name": "r1", "mtu": 1500}]}}],
"exception": {}, "valid": {"0": true}, "comment": ""}]``. With `` mtu 10``,
``"valid"`` is ``{"0": false}`` and ``"exception"`` is ``{"0":
"yangson.exceptions.YangTypeError: {/t:devices/device[name=\"r1\"]/mtu}
invalid-type: not in range"}``.
