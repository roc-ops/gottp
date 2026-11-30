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
     - ``set(source, target="_use_source_", default="_no_default_value_")``: set field ``target`` (default: ``source``) to the value of template variable ``source``, else to ``default``, else to the text ``source``
   * - ``record`` ✅
     - ``record(source, target="_use_source_")``: save the record's ``source`` field as template variable ``target`` (default: ``source``)
   * - ``del`` ✅
     - Delete given keys from group results. ``delete`` is a gottp-only alias; use ``del`` in templates that must also work in TTP
   * - ``expand`` ✅
     - Expand match variable dot-separated name to dictionary
   * - ``itemize`` ✅
     - Produce list of items extracted out of group match results dictionary
   * - ``lookup`` ✅
     - Add a value from a lookup table, or from the results of a template or group parsed before (``template=``, ``group=``, `#306 <https://github.com/roc-ops/gottp/issues/306>`_), to the record
   * - ``str_to_unicode`` ❌
     - Not supported: skipped (Go strings are already Unicode). The ``functions=``/``chain=`` form warns at compile time; the attribute form is skipped with no warning.
   * - ``containsall`` ✅
     - Check if group result contains matches for all given variables
   * - ``exclude`` ✅
     - Invalidate group results if any of given keys present
   * - ``excludeall`` ✅
     - Invalidate group results if all given keys present
   * - ``equal`` ✅
     - ``equal(key, value)``: keep the record when ``key``'s value equals ``value`` (or the template variable ``value`` names), compared by type and value
   * - ``to_int`` ✅
     - ``to_int(*keys, intlist=False)``: convert given keys (all keys without arguments) with Python's ``int()``, or else to float (``"9200.0"`` is ``9200.0``); a value neither reads is kept. ``int()`` reads floats (``3.7`` is ``3``), bools (``True`` is ``1``), ``"1_000"`` and Unicode decimal digits (``"١٢"`` is ``12``), at any size. ``intlist=True`` (the bool only) converts each item of a list. ``nan`` and ``inf``, which TTP turns into floats, are kept as strings, as JSON has no such numbers
   * - ``contains_val`` ✅
     - ``contains_val(key, value)``: keep the record when Python's ``value in data.get(key, "")`` is true: a substring of a string, an item of a list. A ``value`` that isn't a string, tested on a string, raises ``TypeError`` (``contains_val="n, 1"``), as in TTP; quote it (``'1'``)
   * - ``exclude_val`` ✅
     - ``exclude_val(key, value)``: drop the record when a certain key equals a certain value (compared by type and value, as TTP's ``data[key] == value``, so ``exclude_val="n, 1"`` doesn't drop ``"1"``)
   * - ``sformat`` ✅
     - ``sformat(string, add_field)``: sets ``add_field`` to Python's ``string.format(**record)``, so format specs and conversions work (``'{x:>5}'``, ``'{x!r}'``). On a ``KeyError`` it formats again with the recorded and template variables under the record's values, and adds no field when that raises ``KeyError`` too, as in TTP. A template variable whose getter found nothing (``gethostname`` without a prompt) is not a field, as in TTP. Any other exception (``{x:d}`` on text, a positional ``{0}``) fails the parse. Quote the format string (``sformat="'{x}-{y}', z"``): an unquoted one works in gottp, with a compile warning, but Python TTP evaluates it as a Python expression and fails. A ``to_ip`` value in the record is its text in gottp, where TTP's is an ``IPv4Interface``: ``{ip!r}`` gives ``'10.1.2.3/24'``, not ``IPv4Interface('10.1.2.3/24')``, and ``{ip:x}`` fails where TTP formats the address
   * - ``items2dict`` ✅
     - Combine values of key_name and value_name keys in key-value pair
   * - ``to_ip`` ✅
     - ``to_ip(ip_key, mask_key)``: set ``ip_key`` to the IP interface ``"ip/mask"`` (a prefix length, or an IPv4 netmask or hostmask), as Python's ``ipaddress.ip_interface``: ``10.0.0.1`` and ``255.255.255.0`` give ``"10.0.0.1/24"``. gottp holds the interface as that text; a pair that isn't an interface is kept
   * - ``cerberus`` ✅
     - ``cerberus(schema, log_errors=False, allow_unknown=True, add_errors=False)``: keep the record when it validates against the Cerberus schema in the template variable ``schema`` names; with ``add_errors=True``, keep an invalid record too, with Cerberus's errors as ``validation_errors``. See `Validation with Cerberus`_
   * - ``validate`` ✅
     - ``validate(schema, result="valid", info="", errors="", allow_unknown=True)``: keep the record and add the verdict as ``result``, ``info`` formatted with the record (as ``sformat``) as ``info``, and Cerberus's errors as ``errors``. See `Validation with Cerberus`_
   * - ``macro`` ✅
     - Run the record through a macro; see :doc:`../Macro Tag/Macro Tag`
   * - ``void`` ✅
     - Discard the record

``functions=`` and ``chain=`` list group functions separated by ``|``. Group
function attributes, ``macro=``, ``void`` and ``functions=``/``chain=`` run in
the order they appear on the ``<group>`` tag, as in TTP, and the first one
that drops a record stops the rest. Missing variables are filled from
``default=`` and ``default()`` before any function runs.

The built-in functions take their arguments as their Python definitions do:
positional or by keyword (``equal="key='k', value='a'"``,
``set="source='zz', target='t', default='d'"``), with the defaults above, as
Python values (``set="zz, default=1"`` sets the int ``1``). A call Python
rejects (a missing or extra argument, an unknown keyword, an argument given
twice) fails the parse with Python's ``TypeError`` when a record reaches the
function, as TTP's does: ``equal="k, a, b"`` gives ``equal() takes 3
positional arguments but 4 were given``.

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

``set="source, target, default"``

Sets field ``target`` (``source`` without it) to the value of the template
variable ``source`` (or of a variable a ``record()`` saved). When there is no
such variable, ``default`` is the value, and without ``default`` the text
``source`` itself. ``set("zz", default="d")`` and ``set(source="zz",
target="t", default="d")`` work as in TTP.

gottp extension: when ``target`` is ``source`` itself (no ``target`` given),
gottp reads the record's own ``source`` field before taking the text
``source``, so ``set="k"`` on a record that matched ``k`` keeps the match. TTP
replaces it with the text ``"k"``. With another ``target`` gottp gives TTP's
result: ``set="a, b"`` on a record that matched ``a`` sets ``b`` to the text
``"a"``. A list or dict ``source`` or ``target`` raises ``TypeError``
(unhashable), as in TTP.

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

``expand=""``

Expands the record's dot-separated keys into nested dictionaries. It takes no
arguments: ``expand="x"`` raises ``TypeError``, as in TTP.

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

``lookup="key, name='table', add_field=False, replace=True, update=False"``

Looks up the record's value of ``key`` in a lookup table and adds what it
finds: as the field ``add_field``, merged into the record with
``update=True`` (for a dict), or else in place of the key's value, as in
Python TTP:

.. code-block:: xml

   <lookup name="apps" load="ini">
   [ips]
   10.0.0.1 = app_1
   </lookup>

   <group name="arp" lookup="'ip', name='apps.ips', add_field='app'">
   Internet {{ ip }} {{ mac }}
   </group>

``Internet 10.0.0.1 aaaa.bbbb.cccc`` gives
``{"arp": {"ip": "10.0.0.1", "mac": "aaaa.bbbb.cccc", "app": "app_1"}}``.
See :doc:`../Lookup Tables/Lookup Tables` for every argument, and for the
``template=`` and ``group=`` sources, which read another template's or a
group's results (`#306 <https://github.com/roc-ops/gottp/issues/306>`_).

Validation with Cerberus
------------------------

``validate`` and ``cerberus`` validate each record with Cerberus, as Python
TTP does: gottp ports Cerberus 1.3.8 (the version TTP's ``full`` extra
installs), so the verdicts, the ``errors`` dicts and their messages are
Cerberus's. The schema is the template variable the ``schema`` argument
names; one that names no variable, or an empty one, leaves the records as
they are (TTP logs an error). ``allow_unknown`` is ``True`` by default, as
in TTP, so fields the schema doesn't name are allowed. Validation reads a
copy of the record: a ``default`` or ``rename`` rule doesn't change it.

Every rule of Cerberus's ``Validator`` works: ``type``, ``required``,
``nullable``, ``empty``, ``allowed``, ``forbidden``, ``contains``,
``regex``, ``min``, ``max``, ``minlength``, ``maxlength``,
``schema`` (for a dict or a list's items), ``items``, ``keysrules``,
``valuesrules``, ``dependencies``, ``excludes``, ``anyof``, ``allof``,
``oneof``, ``noneof`` and their shortcuts (``anyof_type``), ``readonly``,
``default``, ``rename``, ``purge_unknown``, ``allow_unknown``,
``require_all`` and ``meta``.

.. code-block:: xml

   <vars>
   intf_schema = {
       'description': {'required': True, 'type': 'string'}
   }
   </vars>

   <group name="interfaces*" validate="intf_schema, info='{interface} has description', result='ok', errors='errors'">
   interface {{ interface }}
    description {{ description | ORPHRASE }}
   </group>

On ``interface Lo0`` and ``interface Lo1`` / `` description up``, this gives
``{"interface": "Lo0", "ok": false, "info": "Lo0 has description", "errors":
{"description": ["required field"]}}`` and ``{"interface": "Lo1",
"description": "up", "ok": true, "info": "Lo1 has description", "errors":
{}}``.

``regex`` is a Python regex, which gottp runs with Go's RE2 engine, so it
has gottp's regex limits: a lookahead or lookbehind (``(?=...)``,
``(?<!...)``), a backreference (``\1``), a conditional or atomic group, a
possessive quantifier (``a++``) or a ``\N{name}`` escape whose name is a
Unicode name alias or a Hangul syllable name (other ``\N{name}`` escapes
work) fails the compile, as does a pattern Python rejects (TTP raises
``re.error`` when a string value reaches the rule).

A field's rules run in the order they were written, as in Cerberus: gottp
keeps the written order of a ``<vars>`` schema's dicts (python, json and
yaml ``<vars>``), and a saved template keeps it; a template saved by an
older gottp doesn't, so recompile it from its text. A record's fields keep
no order, so a record whose renamed fields would depend on it fails the
parse, with an error naming the two fields and the record: a record with
two fields renamed to the same name (both ``desc`` and ``descr`` with
``{'desc': {'rename': 'description'}, 'descr': {'rename': 'description'}}``),
or with a field and the field it is renamed to when that one is renamed
too (``c`` and ``a`` with ``{'c': {'rename': 'a'}, 'a': {'rename': 'b'}}``).
A record with only one of the fields validates as in Cerberus.

A schema Cerberus rejects (an unknown rule or type, a constraint of the
wrong type) fails the compile with Cerberus's ``SchemaError``; TTP raises
it when the first record reaches the function. A schema passed to ``Parse``
is checked when the function first runs, and its dicts' keys are taken in
sorted order, so it fails the parse where that order could change the
result: a field with a rule that can stop its other rules
(``dependencies``, ``schema``, ``items``, ``keysrules``, ``valuesrules``
or a logical rule such as ``anyof``) and another rule after it. Rules that
take Python code (a lambda for ``coerce`` or ``check_with``) can't be
written in gottp's ``<vars>``, so such a schema fails the compile too
(`details <https://github.com/roc-ops/gottp/blob/main/test/comparison/KNOWN_DIFFERENCES.md#cerberus-validation>`__).

Function Chaining
-----------------

Multiple functions are chained with ``|``:

.. code-block:: xml

   <group name="interfaces" functions="contains('ip') | record('interface', 'last_interface') | del('mask')">
   interface {{ interface }}
    ip address {{ ip }}/{{ mask }}
   </group>

Functions are executed in the order specified.

