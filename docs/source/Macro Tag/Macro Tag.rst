Macro Tag
=========

The ``<macro>`` tag holds inline functions that process matches, records,
inputs and outputs.

Macro Languages
---------------

* **Starlark** (default): a ``<macro>`` without a ``language`` attribute.
  Starlark has Python's syntax for most code, and gottp adds Python built-ins
  and some Python-only syntax, so most TTP macros run unchanged. See
  `Starlark Macros`_.
* **JavaScript**: ``language="js"`` or ``language="javascript"``, run with
  goja. A gottp extension; TTP has no JavaScript macros.
* **Python**: gottp doesn't run ``language="python"`` macros. See
  `Python Macros`_.
* **Go**: functions registered from Go code. See `Native Go Macros`_.

Leave ``language`` out for TTP macros:

.. code-block:: xml

   <macro>
   def process_data(data):
       return data.upper()
   </macro>

A JavaScript macro sets ``language="js"``:

.. code-block:: xml

   <macro language="js">
   function processData(data) {
       return data.toUpperCase();
   }
   </macro>

_ttp_ Dictionary
----------------

In Python TTP, macros get ``_ttp_``, a dict with the template's variables, its
functions and TTP's parser objects. In a Starlark or JavaScript macro gottp's
``_ttp_`` holds the data (`#206 <https://github.com/roc-ops/gottp/issues/206>`_,
`#331 <https://github.com/roc-ops/gottp/issues/331>`_):

* ``_ttp_["vars"]``: the template's ``<vars>``, the variables passed to the
  parse, and the variables of the input being parsed (``getfilename`` and the
  other getters' values, and values ``record()`` saved for the input). After
  the last input, as for an output macro, they are that input's.
* ``_ttp_["global_vars"]``: the variables ``record()`` and
  ``count(globvar=...)`` saved during the parse. A template's child
  ``<template>``\ s share them, as in TTP, so a later child reads what an
  earlier one saved (`#339 <https://github.com/roc-ops/gottp/issues/339>`_).
  Each ``Parse`` starts with none; TTP's last for the whole process.
* ``_ttp_["macro"]``: the template's macro functions, by name.
* ``_ttp_["python_major_version"]``: ``3``.

A macro reads the values as they are when it runs:

.. code-block:: xml

   <macro>
   def add_glob_counters(data):
       data.append({"overall_interfaces_up": _ttp_["global_vars"]["overall_interfaces_up"]})
   </macro>

``_ttp_`` and its ``vars`` and ``global_vars`` are read-only: a macro that sets
a key in one, or changes a value read from one (``_ttp_["vars"]["l"].append(1)``),
fails the parse. Use ``record()`` to set a variable, or ``copy()`` a dict to
change the copy. ``_ttp_``'s other keys in TTP (``"match"`` and the other
function tables, ``"parser_object"``, ``"results_object"``, ``"template_obj"``,
``"ttp_object"``) hold Python objects, so gottp doesn't give them: reading one
fails the parse with an error that says so, also in a match variable macro,
where a ``KeyError`` would keep the value silently; ``"match" in _ttp_`` is
``True``, as in TTP.

A JavaScript macro's ``_ttp_`` is an object with the same keys:
``_ttp_.vars.myv`` and ``_ttp_["global_vars"]["n"]`` work, and
``_ttp_.macro`` holds the block's functions. Setting, deleting or adding a
property of ``_ttp_``, ``vars`` or ``global_vars``, or of a value read from
them (``_ttp_.vars.lst.push(1)``), throws a ``TypeError``, which fails the
parse; reading ``_ttp_.parser_object`` or another of TTP's objects throws
too.

A block's top-level code sees ``_ttp_`` as TTP's does when it loads the
template, before any parse: ``python_major_version`` is ``3`` and ``vars``,
``global_vars`` and ``macro`` are empty, so ``PY3 = _ttp_["python_major_version"] == 3``
works. Setting a key of ``_ttp_`` at the top level fails the compile, as
``_ttp_`` is read-only in gottp.

Using Macros in Groups
-----------------------

Macros can be referenced in group ``macro`` attribute:

.. code-block:: xml

   <macro>
   def check_interface(data):
       if "Vlan" in data.get("interface", ""):
           data["is_svi"] = True
       else:
           data["is_svi"] = False
       return data
   </macro>

   <group name="interfaces" macro="check_interface">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

A Starlark group macro's ``data`` dict has its keys in Python TTP's order,
the order the record's values were added
(`#376 <https://github.com/roc-ops/gottp/issues/376>`_), so ``data.keys()``,
``for k in data``, ``data.items()`` and ``str(data)`` give TTP's answer:

* the start line's variables, in the line's order;
* a later line's new keys **before** the record's earlier ones (TTP's
  ``result.update(record)``): ``interface {{ intf }}`` then
  `` switchport vlan {{ vlan }}`` gives ``vlan``, then ``intf``;
* a ``joinmatches`` line's new keys after them;
* a match function's fields right after the variable whose function added
  them: ``interface {{ intf | lookup("t", add_field="lk") }} {{ drop }}``
  gives ``intf``, ``lk``, ``drop``; a match ``macro()``'s fields in the order
  its returned dict has them, and a ``let`` or ``copy`` field in call order;
* then the defaults (``default()``, ``set()``), in template order.

A line that comes after a child group's match is TTP's "merge with last"
record: the macro gets the group's last record with the line's new keys
added at the end (``router {{ r }}``, a child group, then `` asn {{ asn }}``
gives ``r``, the child's key, ``asn``).

The keys group functions add before the macro come next, in the order of
the functions (sorted among the keys one function adds), and a child
group's key and the keys of the dicts inside ``data`` (a child record, a
lookup's result, a template variable's dict) have the order TTP's results
gave them (`#410 <https://github.com/roc-ops/gottp/issues/410>`_,
`#414 <https://github.com/roc-ops/gottp/issues/414>`_). A dict a macro
returns keeps the order the macro gave it, for the next macro and the
outputs. A dict whose order gottp doesn't know (one passed to the parse)
has its keys sorted, the same on every parse
(`#365 <https://github.com/roc-ops/gottp/issues/365>`_). A JavaScript
macro's ``Object.keys(data)`` gives the same order, but that JavaScript
puts integer-like keys (``"10"``) first
(`#409 <https://github.com/roc-ops/gottp/issues/409>`_).

The records of one parse share a lookup's result or a template variable's
dict (``lookup(add_field=...)``, ``set``), as Python TTP's records share the
dict itself, and a Starlark group macro gets them as one dict: an edit of it
reaches every record that holds it, as in TTP
(`#383 <https://github.com/roc-ops/gottp/issues/383>`_). A JavaScript macro
gets a copy. With ``ParseStream``, a record already emitted doesn't see a
later record's edit.

Macro Return Values
-------------------

Return values are handled as in Python TTP
(`#97 <https://github.com/roc-ops/gottp/issues/97>`_):

* ``False`` drops the record (or, for a match variable macro, the match).
* ``None``, ``True`` or a number equal to ``True`` (``1``) keeps the data,
  **including changes the macro made to it in place**. A macro can change
  ``data`` and return nothing.
* Anything else replaces the data. For a group macro that is usually a dict.
  A list of key/value pairs (``[["a", 1]]``) is saved as a dict, as in TTP; a
  string, or a list that isn't key/value pairs, fails the parse in both
  engines (``ValueError`` or ``TypeError`` from the dict update). A two-key
  dict in that list is a pair of its keys, as Python's ``dict.update`` reads
  it: ``[{"a": 1, "b": 2}]`` saves ``{"a": "b"}``
  (`#193 <https://github.com/roc-ops/gottp/issues/193>`_).
* A match variable macro that returns a two-item tuple whose second item is a
  dict, ``(value, {"field": ...})``, sets the variable to ``value`` and adds
  the dict's fields.

JavaScript macros follow the same rules (`#188 <https://github.com/roc-ops/gottp/issues/188>`_):
``undefined``, ``null``, ``true`` or ``1`` keeps the data with the changes the
macro made to it, ``false`` drops it, and any other value replaces it.

**Example - Condition Macro:**

.. code-block:: xml

   <macro>
   def validate_interface(data):
       # Only keep interfaces with IP addresses
       if "ip" in data:
           return True
       return False
   </macro>

   <group name="interfaces" macro="validate_interface">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

**Example - Transform Macro:**

.. code-block:: xml

   <macro>
   def enrich_interface(data):
       data["device_type"] = "router"
       data["parsed_at"] = "2024-01-01"
       return data
   </macro>

   <group name="interfaces" macro="enrich_interface">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

Starlark Macros
---------------

Starlark is the default macro language. It is a dialect of Python with no
``import``, no classes and no exceptions. gottp runs a block with the Starlark
options closest to Python (`#205 <https://github.com/roc-ops/gottp/issues/205>`_):
``if``, ``for`` and ``while`` at the top level, a top-level name assigned more
than once, ``while`` loops, ``set()``, and functions that call themselves.
Recursion deeper than about 1,000 calls raises ``RecursionError``, as Python's
recursion limit does (see `Macro Limits`_). ``load()`` is not allowed.

**Globals:** a macro can change its block's module-level dicts, lists and sets,
as in Python, for a counter, a cache or a default record that later macros or
records read (`#190 <https://github.com/roc-ops/gottp/issues/190>`_):

.. code-block:: xml

   <macro>
   counter = {"n": 0}
   def number(data):
       counter["n"] += 1
       data["index"] = counter["n"]
       return data
   </macro>

A parse starts with the block's globals as the block defines them, and its
changes last until the parse ends, across its inputs, groups and outputs.
Python TTP runs a block once per template, so its changes carry over to the
next ``parse()`` of the same parser; in gottp each ``Parse`` starts afresh,
so parses of one compiled template, concurrent ones included, never see each
other's changes. A block's top-level code runs once when the template is
compiled, and a block of functions and constants never runs again. A block
with a dict, list or set among its globals (or a function with one as a
default argument), or that reads ``_ttp_``, runs again for each parse that
uses a Starlark macro, so its top-level side effects (a ``print``) happen at
the compile and once per such parse, where TTP's happen once. A template
loaded with ``LoadCompiledTemplate`` rather than compiled runs every block
again for each ``Parse``.

A block's top-level code that doesn't finish within 200,000,000 Starlark
steps (a few seconds; ``while True:``, perhaps half typed in the editor)
fails the compile, where Python TTP would hang. A macro call has the limits
described in `Macro Limits`_.

**Example:**

.. code-block:: xml

   <macro>
   def add_site(data):
       data["site"] = data.get("interface", "").split("/")[0]
   </macro>

The macro changes ``data`` in place and returns ``None``, so the change is
kept.

**Python built-ins:** Starlark has most of Python's built-ins (``len``, ``str``, ``int``, ``float``, ``sorted``, ``min``, ``max``, ``abs``, ``any``, ``all``, ``zip``, ``enumerate`` and so on). gottp adds the common ones it lacks, with Python 3's behavior (#203):

* ``round(x)`` returns an int, rounding half to even (``round(2.5)`` is ``2``). ``round(x, n)`` returns a float for a float, rounded from its exact binary value as Python does (``round(2.675, 2)`` is ``2.67``), and an int for an int; a negative ``n`` rounds to tens, hundreds and so on.
* ``isinstance(x, T)``, where ``T`` is ``str``, ``int``, ``float``, ``bool``, ``list``, ``tuple``, ``dict``, ``set`` or ``bytes``, or a tuple of them. ``bool`` counts as ``int``, as in Python.
* ``sum(iterable, start=0)``, adding floats as Python 3.12 does (``sum([0.1] * 10)`` is ``1.0``).
* ``map(function, iterable, ...)`` and ``filter(function, iterable)``. These return a list where Python returns an iterator. A ``for`` loop, ``list()``, ``len()`` and indexing work the same, but the function runs on every item at once.
* ``divmod(a, b)`` and ``pow(base, exp[, mod])``.
* ``bin(n)``, ``oct(n)`` and ``hex(n)`` (#212).
* ``str(x)`` and ``repr(x)`` give Python's text of a value (#233, #332): a string in Python's quotes and escapes (``repr("a")`` is ``'a'``, ``repr("it's")`` is ``"it's"``), lists, tuples, dicts and sets as Python writes them (``str(["a", 1])`` is ``['a', 1]``, ``str({"k": "v"})`` is ``{'k': 'v'}``, ``str((1,))`` is ``(1,)``, ``str(set())`` is ``set()``), ``bytes`` as ``b'x'`` and a float as Python's ``repr`` (``str(1000000.0)`` is ``1000000.0``, where Starlark writes ``1e+06``). A dict keeps its insertion order. ``print(...)`` writes the same text, with ``sep`` and ``end`` (#367); each ``print`` call writes a line, so ``end=""`` still ends it, and ``file=`` other than ``None`` raises ``TypeError``.
* ``"..." % args`` and ``"...".format(...)`` are Python's (#332): ``%s`` and ``{}`` write ``str(x)``, ``%r`` and ``{!r}`` write ``repr(x)``, and the flags, widths, precisions and format specs Python takes work (``"%-5s|%05.1f" % (s, x)``, ``"{:>8}".format(s)``, ``"{:,}".format(n)``), where Starlark rejects them. A number's remainder (``n % 2``) is Starlark's ``%``, which is Python's.
* ``len(s)`` counts a string's characters, not its UTF-8 bytes, so ``len("é")`` is ``1`` (#341). Indexing and slicing a string (``s[0]``, ``s[-1]``, ``s[:3]``, ``s[::-1]``) and the offsets of ``find``, ``rfind``, ``index``, ``rindex``, ``count``, ``startswith`` and ``endswith`` count characters too, as in Python. A string that is all ASCII works as before.
* ``type(x) == str`` is ``True`` for a string, as in Python, and so for ``int``, ``float``, ``bool``, ``list``, ``tuple``, ``dict``, ``set`` and ``bytes``, with ``!=``, ``type(x) in (str, bytes)`` and ``not in`` (#341). ``type(True) == int`` is ``False``, as in Python. ``type(x)`` returns a type object (#367): ``str(type(x))`` is ``<class 'str'>``, ``type(x).__name__`` is ``'str'``, ``type(x)(v)`` makes a value and ``isinstance(x, type(y))`` works. A macro written for gottp when ``type(x)`` returned Starlark's type name keeps working where it compares the call itself: ``type(x) == "dict"``, ``type(x) != "string"``, ``type(x) in ("int", "float")``. A type object kept in a variable and compared with a string later (``t = type(x)``, then ``t == "dict"``) is ``False``, as in Python. The type built-ins (``str``, ``int``, ``dict`` and so on) are type objects too, so ``{str: f}[type(x)]`` finds ``f``, ``str in [type(1), type("a")]`` is ``True`` and ``str(int)`` is ``<class 'int'>``. ``hash(type(x))`` fails, as Starlark's ``hash`` takes only strings and bytes.

Their errors are worded as Python's (``TypeError: type str doesn't define __round__ method``), except a wrong number of arguments, which Starlark reports in its own words. Known differences, all from Starlark's types:

* ``pow`` of a negative number to a fractional power raises ``ValueError``, because Starlark has no complex numbers. ``pow`` with a float uses Go's ``math.Pow``, which can differ from Python in the last bit or two.
* ``divmod`` returns a tuple, which is a list in the results, as in Python TTP's JSON output.
* ``s %= args`` and ``n **= 2`` are Python's ``%`` and ``**``, as ``s = s % args``. One whose target has a call in it (``d[f()] %= 1``) fails the compile, since gottp evaluates the target twice; assign the key to a variable first.

**Python syntax:** a ``<macro>`` block is Python in TTP, so gottp reads these things Starlark lacks as Python does, and a block that uses them runs instead of being skipped with a compile warning (#212, #228):

* A generator expression that is a call's argument, such as ``any(c.isdigit() for c in s)``, ``sum((int(x) for x in parts))`` or ``f(a, (x for x in y))``, is run as a list comprehension (``[...]``). It gives the same items, all computed at once, where Python computes each when it is asked for, so ``any`` and ``all`` don't stop at the first match (a difference only when an item's expression has side effects or raises). A generator expression anywhere else, such as ``g = (x for x in y)``, fails the compile with an error naming it: a list can be iterated again where Python's generator can't, so ``list(g)`` twice, or ``zip(g, g)``, would give different results. Write a list comprehension instead.
* Adjacent string literals are joined, as in Python: ``"a" "b"`` is ``"ab"``, also across lines in brackets, and ``"%s-" "%s" % (a, b)`` formats the joined string.
* ``\N{name}`` escapes, such as ``"\N{BULLET}"``, are the character Unicode names, in any case (``\N{bullet}``). Unicode's name aliases and Hangul syllable names are not known, so a block that uses one is skipped with a compile warning.
* An escape Python doesn't know in a string, such as ``"\d+\.\S+"`` or a docstring with ``\S``, keeps its backslash, as in Python (which warns). ``"\xe9"`` and ``"\351"`` are ``é``, as in Python. Raw strings, comments and valid escapes are left alone. String prefixes are read as in Python: upper case (``R"\d"``, ``B"x"``, ``Rb"x"``), ``br"x"`` and ``u"x"``.
* ``x is y`` and ``x is not y`` (#364). ``x is None``, ``x is True`` and ``x is False`` are exact, as are lists, dicts, sets and functions: ``[1] is [1]`` is ``False`` and ``x is x`` is ``True``. Starlark's strings, numbers, bytes and tuples have no identity, so for them ``is`` means the same type and ``==`` (``"ab" is s`` is ``True`` when ``s == "ab"``), where CPython's answer depends on string interning and its small-int cache. ``is`` with a str, bytes or number literal (``s is "Gi1/0"``, ``n is 1001``) fails the compile with an error saying to use ``==``, as CPython warns there and its answer is the interpreter's. ``type(x) is str`` is ``type(x) == str``.
* Chained comparisons (#377): ``0 < x < 10``, ``0 < len(x) < 5`` and ``a == b != c``, with ``in``, ``not in``, ``is`` and ``is not`` too. Each operand is evaluated once, in Python's order, and the comparison stops at the first false link, as in Python.
* Chained assignment (#377): ``a = b = []`` and ``d["k"] = n = 0`` evaluate the value once and assign it to each target, left to right, so ``a is b``. A target that needs a rewrite of its own (``d[2 ** 2] = n = 0``) or that spans several lines fails the compile with an error saying how to write it.
* Unpacking (#377): ``{**a, "k": 1, **b}`` merges the dicts in order; ``[*a, 1]``, ``(*a, 1)``, ``{*a, 1}``, ``x = *a, 1`` and ``return *a, 1`` unpack any iterable, a string by its characters, with Python's ``TypeError`` for one that isn't; ``a, *b = x``, ``a, *b, = x`` and ``first, *rest, last = x`` raise Python's ``ValueError`` for too few values.
* ``del d[k]``, ``del lst[i]``, ``del d[1, 2]`` (the key ``(1, 2)``), ``del (d[k])`` and ``del a[k], b[j]`` (#377), with Python's ``KeyError`` and ``IndexError``; ``del lst[1:3]``, ``del lst[::2]``, ``del name`` and ``del a, b[0]`` (#407). Any read of a name after its ``del``, until it is assigned again, fails the macro with Python's ``NameError`` (``UnboundLocalError`` in the function that deleted it), and so does ``del`` of a name with no value (with Starlark's message where the name was never assigned). A starred target inside a target in brackets (``a, (b, *c) = x``) fails the compile with an error saying so.
* A loop's ``else`` (#407): ``for x in y: ... else: ...`` and ``while c: ... else: ...`` run the ``else`` when the loop ends without a ``break``, as in Python; a ``break`` in a loop inside it, or in that loop's own ``else``, is told apart.
* Starred loop targets (#407): ``for a, *b in rows`` and ``[b for a, *b in rows]`` unpack each item as ``a, *b = item`` does, with Python's ``ValueError`` for too few values; ``[a, *b] = x`` and ``(a, *b) = x`` are ``a, *b = x``.
* The walrus operator (#407), with Python 3.12's semantics: ``if (n := len(x)) > 1:``, ``elif m := re_match(...):``, ``while (line := next_line()):``, ``f(n := 1)``, ``d[k := key(x)]`` and ``[y for x in data if (y := f(x))]``. The name is bound in the function (or ``lambda``, or the block's top level) the walrus is in, also from inside a comprehension, so ``y`` above is set after the comprehension, as in Python; a function inside it reads the current value. In ``a and (n := b)`` or ``x if c else (n := y)`` the name is bound only when that part runs, and reading a name no walrus or assignment has bound yet fails with Python's ``NameError`` or ``UnboundLocalError``. A walrus Python rejects fails the compile with Python's ``SyntaxError`` message: one that isn't in brackets, a call's argument or an ``if``, ``elif`` or ``while`` header (``y := 1`` as a statement, ``x = y := 1``), whose target isn't a name (``(a.b := 1)``), in a comprehension's iterable, or rebinding a comprehension's iteration variable. A walrus in a generator expression whose name is used anywhere outside the generator (``any((m := x) > 1 for x in y)``, then ``m``) fails the compile too, with an error naming it: gottp computes the generator as a list, so ``m`` would be left bound to the last item's value, where Python's generator stops at the first true one. Write a list comprehension or a loop. One whose name nothing outside the generator uses, and with no ``lambda`` in the generator, runs (``sum(1 for c in d if (t := c))``): the difference can't be seen.
* ``assert x`` and ``assert x, "message"`` (#377) raise ``AssertionError`` with Python's message (``str()`` of the value); the message is evaluated only when ``x`` is false.
* ``**`` and ``**=``, with Python's precedence: ``-2 ** 2`` is ``-4``, ``2 ** 3 ** 2`` is ``512``, ``2 ** -1`` is ``0.5``, and ``0 ** -1`` raises ``ZeroDivisionError``, as ``pow`` does.
* Set displays, ``{1, 2}``, and set comprehensions, ``{x for x in y}``, are Starlark sets, as ``set([1, 2])``. A set iterates its items in the order they were added, where Python's order follows their hashes (``{3, 1}`` is ``{1, 3}`` in Python), so sort a set before you build a list or text from it. ``{}`` is still an empty dict, as in Python.
* ``bool`` is an ``int`` (#416): ``1 == True``, ``0 == False``, ``[1, 2] == [True, 2]``, ``True in [1]``, ``{1: "a"}[True]``, ``{1: "a"}.get(True)``, ``[1, 2][True]``, ``[1, True].count(1)`` and ``[0, 1].index(True)`` are Python's, and keys Python takes for one are one: ``{1: "a", True: "b"}`` is ``{1: "b"}``, ``set([1, True])`` has one item, and ``d[True] = v``, ``d.update({True: v})``, ``d.pop(True)``, ``d.setdefault(True, v)`` and ``del d[True]`` use the key ``1`` that ``d`` has. Sets, dict merges and tuple keys follow Python too: ``{1} | {True}`` is ``{1}``, ``{1, 2} - {True}`` is ``{2}``, ``{1, 2} & {True}`` is ``{True}``, ``{1} ^ {True}`` is ``set()``, and so for the set methods and ``|=``, ``-=``, ``&=`` and ``^=`` (which change a set in place); ``{1: "a"} | {True: "b"}``, ``d |= e`` and ``{**a, **b}`` are ``{1: 'b'}``; ``(True, "x") in {(1, "x"): 1}`` is ``True``; and ``{1: "a", True: "b", 1.0: "c"}`` is ``{1: 'c'}``. ``True < 2``, ``sorted([True, 0, 2])``, ``min``, ``max``, ``abs(True)``, ``range(True, 3)``, ``"abc"[True]``, and ``&``, ``|``, ``^`` and ``-`` with a bool are Python's. ``+``, ``*``, ``//``, ``%`` and unary ``-`` with a bool (``True + 1``, ``-True``), and a comparison or ``-`` of a bool held in a name with a number literal (``x < 2``, ``x - 1``), fail the macro, where Python computes them; write ``int(b)``.
* A string is iterated by its characters: ``for c in s``, comprehensions, ``list(s)``, ``tuple(s)``, ``set(s)``, ``sorted(s)``, ``reversed(s)``, ``enumerate(s)``, ``zip(s, t)``, ``any(s)``, ``all(s)``, ``min(s)``, ``max(s)`` and ``sep.join(s)`` (Starlark raises ``string is not iterable``). A block that defines its own function or variable named ``list``, ``sorted`` and so on keeps it.

Line numbers in compile errors are the block's own. A column can be a few characters further right than written, after a rewritten escape, a bracket added for a generator expression, a ``+`` added between strings, a ``**``, set display, unpacking, ``del``, ``assert`` or walrus rewritten as a call, or a chained comparison or assignment rewritten.

Python syntax that still doesn't compile, so the block is skipped with a compile warning as before: f-strings, ``import``, ``class``, ``try``, ``with``, ``global`` and ``nonlocal``. A string is still not iterable when it is unpacked (``a, b = "ab"``, ``f(*s)``): the macro raises when it runs.

JavaScript Macros
-----------------

JavaScript macros (``language="js"``) use the goja runtime. They are a gottp
extension: Python TTP reads every ``<macro>`` as Python.

Every ``<macro language="js">`` block runs in a call's VM, in order, so the functions of every block exist and a later block's function replaces an earlier one's of the same name (#366). A block whose top-level ``let`` or ``const`` repeats an earlier block's throws a ``SyntaxError`` as it runs, and so fails every parse of the template with an error naming the block, as a block whose top-level code throws does (see `Macro Limits`_). A Starlark block differs: one whose syntax doesn't compile is skipped with a compile warning, as Python TTP skips it, and one whose top-level code raises fails the compile. gottp compiles a JavaScript block as it runs it, so a JavaScript block with a syntax error fails every parse too, where a Starlark block with one is skipped.

Numbers reach a JavaScript macro as JS numbers (float64). An integer beyond int64, such as one from a JSON ``<vars>`` or ``<lookup>`` (a ``*big.Int`` in gottp), and a ``uint64`` from ``to_int`` are numbers too, rounded to the nearest float64 beyond 2\*\*53, as such JSON ints were before gottp kept their digits. They are not BigInts, since JS arithmetic that mixes a BigInt and a number throws.

**Example:**

.. code-block:: xml

   <macro language="js">
   function addSite(data) {
       data["site"] = data["interface"].split("/")[0];
       return data;
   }
   </macro>

Python Macros
-------------

gottp doesn't run ``language="python"`` (or ``"py"``) macros
(`#104 <https://github.com/roc-ops/gottp/issues/104>`_). Such a template
compiles with a warning, and a parse that calls a macro such a block defines
(a top-level ``def``) fails with ``ErrPythonMacro`` (``gottp doesn't run
Python macros``), whichever block comes first and whatever language the other
blocks are. While the template has a Python block, a call of a macro no block
gottp runs defines fails the same way, where TTP would skip it: the Python
block might define it another way (``f = lambda ...``). A Go macro of the name
(``CompileOptions.Functions.Macro``) runs instead. An earlier ``python`` build tag, meant
to run them in CPython through CGO, never compiled and has been removed.

You don't need it to port TTP macros. Leave ``language`` off: the macro runs as
Starlark, with the Python built-ins and syntax described in
`Starlark Macros`_. That is how gottp runs TTP's own test suite. Python syntax
Starlark still lacks (f-strings, ``import``, ``try``, ``with``, ``class``)
has to be rewritten, or the work moved into a
`Native Go macro <Native Go Macros_>`_.

Native Go Macros
----------------

A Go macro is a ``gottp.MacroFunc`` passed in ``Functions.Macro``, either at
compile time (``CompileOptions``) or per parse (``ParseOptions``). It takes
precedence over a ``<macro>`` function with the same name, and a per-parse
macro over a compile-time one. A per-parse macro is seen only by the
``Parse`` call it is passed to, also when several calls on one compiled
template run at once (`#85 <https://github.com/roc-ops/gottp/issues/85>`_).

**Function Signature:**

.. code-block:: go

   type MacroFunc func(
       data map[string]interface{},
       args []string,
       kwargs map[string]interface{},
   ) (map[string]interface{}, bool, error)

Return the record and ``true`` to keep it, ``false`` to drop it, or an error to
fail the parse.

**Example:**

.. code-block:: go

   import "github.com/roc-ops/gottp"

   func dsBonded(
       data map[string]interface{},
       args []string,
       kwargs map[string]interface{},
   ) (map[string]interface{}, bool, error) {
       dsIntf, ok := data["ds-intf"].(string)
       if !ok {
           return data, true, nil
       }
       if len(dsIntf) > 0 {
           lastChar := dsIntf[len(dsIntf)-1]
           if lastChar == '*' {
               data["ds-intf"] = dsIntf[:len(dsIntf)-1]
               data["ds-bonded"] = true
               data["ds-impaired"] = false
           } else if lastChar == '#' {
               data["ds-bonded"] = true
               data["ds-impaired"] = true
           } else {
               data["ds-bonded"] = false
               data["ds-impaired"] = false
           }
       }
       return data, true, nil
   }

   const template = `<group name="show_cable_modem*" macro="ds_bonded">
   {{ mac-address | MAC | mac_eui }} {{ ip-address | IP }} {{ us-intf }} {{ ds-intf }} {{ status }}
   </group>`

   compiled, err := gottp.CompileTemplateWithOptions(template, &gottp.CompileOptions{
       Functions: &gottp.Functions{
           Macro: map[string]gottp.MacroFunc{"ds_bonded": dsBonded},
       },
   })

The older ``compiled.NewRuntime().GetMacroRegistry().RegisterGoMacro(name, fn)``
still works with ``Runtime.Parse``, but is deprecated.

**Performance Benefits:**

A Go macro works on Go maps directly, with no conversion to and from
Starlark or JavaScript values, so it is the fastest kind of macro. Go macros
can't be written inside a template.

**Where a Go macro can run:** a Go macro takes a map, so it runs where the macro gets a dict:

* group macros (``macro=``, and ``macro()`` in ``chain=`` or ``functions=``);
* output macros on ``per_template`` results of named groups.

Anywhere else it is a parse error: on ``per_input`` output results, which are a list; on ``per_template`` results when the template has an anonymous group (a ``<group>`` without ``name``), which are also a list; and in match variable and input macros, which get a string. Use a custom function of that scope (``Functions.Output``, ``Functions.Match``, ``Functions.Input``) instead.

Macro Limits
------------

Every call of a Starlark or JavaScript macro in a parse (a group, match
variable, input or output macro, with every function it calls) runs with
limits (`#330 <https://github.com/roc-ops/gottp/issues/330>`_), set with
``gottp.MacroLimits`` in ``CompileOptions.MacroLimits`` (for every parse of
the template) or ``ParseOptions.MacroLimits`` (for one parse, field by field
over the compile's):

* ``MaxSteps``: the most Starlark execution steps one call may take, about
  150 million a second. JavaScript has no step count.
* ``Timeout``: the longest one call may run.
* ``MaxDepth``: the deepest one call may nest function calls.
* ``ParseSteps``: the most Starlark steps all the macro calls of one parse
  may take together (`#363 <https://github.com/roc-ops/gottp/issues/363>`_).
* ``ParseTimeout``: the longest one whole parse may run, macros or not. The
  parse checks it between records, and a running macro call checks it as it
  checks ``Timeout``. Matching a group's lines against the input happens
  before its records and isn't checked, so a parse can run past
  ``ParseTimeout`` by as long as that matching takes. The time a
  ``ParseStream`` callback takes with its records doesn't count.

With child templates, one parse's ``ParseSteps`` and ``ParseTimeout`` bound
every child and the outputs after them together.

A call past ``MaxSteps`` or ``Timeout``, or a parse past ``ParseSteps`` or
``ParseTimeout``, fails the parse with an error that matches
``gottp.ErrMacroLimit`` and names the macro (``ParseTimeout``'s also matches
``context.DeadlineExceeded``); one past ``MaxDepth``
fails it with Python's ``RecursionError: maximum recursion depth exceeded``,
as Python TTP's parse fails. A zero field takes the default and a negative one
turns the limit off. The defaults:

==================  ========================  ==========================
Limit               Default                   With ``Sandbox``
==================  ========================  ==========================
``MaxSteps``        none                      100,000,000 (about 0.7 s)
``Timeout``         none                      2 s
``MaxDepth``        1,000 (Python's)          1,000 (at most 3,000)
``ParseSteps``      none                      none
``ParseTimeout``    none                      30 s
==================  ========================  ==========================

With a memory budget (``Sandbox`` or ``ParseAlloc``), a JavaScript array's
iteration (a ``for...of`` loop, a spread, ``Array.from``, ``new Map(pairs)``,
``new Set(a)``, ``Object.fromEntries(pairs)``) counts each item as it steps to
it, at what a spread keeps of it (about 20 bytes), so a loop over a long array
goes on and a spread fails once its items are more than the budget has left.
A spread, a rest element or ``Array.from`` (of an array, a ``Map``, a ``Set``
or a typed array) first asks that what it holds at once as its array grows
fit beside the live heap within the budget, so it fails rather than pass
the budget by more than an eighth, and the garbage its steps make while it runs
is collected within what is left beside what it holds, a spread into a call that
grows an array until the call returns; an array's items no check counted (a
``push`` loop's) are counted when it is iterated (an array item with its own
items, a typed array at its bytes; at a fixed size whatever they hold, what lies
a level deeper, a plain object's property values and a ``Map``'s or a ``Set``'s
entries, which can pass at several times the count; the count stops past twice
the budget), and what they grew by since each time it is iterated again with
its length changed or the heap having allocated 64 KiB or a 16th of the count
since; a call's spread asks 84 bytes
an item more, and 112 more when the function it reaches makes an ``arguments``
object of them (one that reads ``arguments``, called directly, bound, through
``Function.prototype.call``, or with the spread given to ``bind``), or when
gottp can't resolve the callee (a ``Proxy``, a bound ``call``, one the spread's
own items name), held until the callee returns, and 32 bytes more for each
item goja's stack holds already when the spread will grow it; each of a call's
several spreads asks what the earlier ones hold beside its own, whatever the
callee (``f``, ``Math.max``, ``Array.of``, ``push``), and a spread into
``push``, ``unshift`` or ``splice`` of an array asks 20 bytes for each item the
array holds already (its slot in the old copy at the last growth) and, for each
item it adds, 20 more and 64 more if it is past a quarter of the array's length
(the copies its growth leaves), and counts 4 more for each added item, whether
the grower is called on the array (``a.push(...b)``), through
``Function.prototype.call`` (``p.call(a, ...b)``, ``[].unshift.call(a, ...b)``,
``Array.prototype.splice.call(a, i, 0, ...b)``, ``p.call(...ab)`` with the
array the spread's first item, ``Function.prototype.call.bind(a.push)``), bound
to it by ``bind`` (``a.push.bind(a)``: 48 bytes an item more for each bound
function, whose call copies its arguments), given its list by
``Function.prototype.apply`` or ``Reflect.apply`` (``a.push.apply(a, b)``,
``Reflect.apply(Function.prototype.call, a.push, [a, ...b])``), or on a
``Proxy`` of an array (its length read past the traps, 64 bytes for every added
item); a call's only spread that asks more than is left collects the heap and
then asks, of the 64, only what the runtime's next collection leaves (a call's
several spreads ask the 64 in full); an
array-like (``[].push.call({length: 0}, ...b)``) counts 80 bytes an item more;
any other callee but a script's function, ``bind`` or a built-in that keeps
none of its arguments (``Math.max``, ``Math.min``, ``Math.hypot``,
``String.fromCharCode``, ``String.fromCodePoint``, ``Date.UTC``) may keep every
item, as a ``Proxy`` with an ``apply`` trap may, and asks at least 640 bytes an
item with the call's own, as a spread into ``push`` on a ``Proxy`` of an array
or an array-like does (a ``Proxy`` with no ``apply`` trap is asked as the
function it wraps; ``Array`` and ``Array.of`` with ``Array`` or no constructor
as its ``this`` count 16 bytes an item, and ``Array.of`` with another
constructor is asked as keeping every item); a spread
given to ``bind`` counts 48 bytes an item and, bound to ``push``, ``unshift`` or
``splice`` with an array, what that spread into the array asks, bound to a
script's function 48 more for each bound function it is reached through
and what it keeps (to one that makes ``arguments``, 48 and the larger of 244,
what a later call of it makes, and 144 with 48 for each bound function: 292
through one or two), and to a
callee that may keep them, at least 640 (a bound ``bind`` or ``call``, as
``Function.prototype.bind.bind(f)``, is asked as the function it was bound
to); a script's function that makes an ``arguments`` object or a rest parameter
of the spread counts 144 or 32 bytes an item as kept, which a closure, a
generator or a bound function it returns may hold: part of what the call asks,
it stays counted once the function returns, and what a bound function's call
copies past it, or a built-in keeps, is counted at the spread's last item; a
spread into a grower holds the array's old copy (20 bytes an item) beside its
growth until the call returns, and an eighth of the copies its growth leaves
is asked past any collection, which marks those made while it runs as live; a
bound function's call keeps its own arguments
where gottp reads them only when ``bind`` was given none past its ``this``;
``Function.prototype.apply``, ``Reflect.apply`` and ``Reflect.construct`` of a
list ask 32 bytes an item past what their function makes of each, as for a
spread (144 for an ``arguments`` object, 16 for a rest, none for a function that
makes neither or a built-in that keeps none (``Math.max``, ``Math.min``,
``Math.hypot``, ``String.fromCharCode``, ``String.fromCodePoint``,
``Date.UTC``), 16 for ``Array`` or ``Array.of`` with ``Array`` or no
constructor as its ``this``, 608 for ``Array.of`` with another constructor or
a ``this`` gottp can't know, and 196 for a generator, an async, a bound or any
other function, 16 more through ``call``), 256 into a grower beside its
growth, held while the function runs, and what a script's function they reach
keeps of it (``Array.of`` with another constructor: 96 bytes an item) stays
counted, as for a spread; a derived class with no constructor of its own
(``class D extends B {}``) is asked as the parent it constructs with every
argument, through each level, or as a callee that may keep every item when
that parent is a ``Proxy`` with a ``construct`` trap (one with none is read
as its target); an item that
is an accessor or isn't writable counts 48 bytes past its value, a BigInt 48,
and neither is exported; a source that grows while
it is spread asks 640 bytes for each item past the length it was asked at; and the garbage a macro
makes between its checks, measured at each check and every millisecond
besides (a function's own loop makes no checks; the timer acts by what the
heap allocated, not how often it runs, reads no heap the parse began beside,
and counts what the heap allocated while a collection it asked marked as the
parse's garbage, shared among the parses measured together; beside a host
holding the heap or not, a parse fails once what it keeps and that garbage
would pass its budget by an eighth (by none, read without what the host let
go of, when a collection began in its hold and ended it, and no other
parses with a budget ran in the hold), unless other
parses with a budget run,
and may fail beside other work making garbage fast;
with one CPU, ``GOMAXPROCS=1``, a script making garbage while keeping its
arguments may pass its budget by up to about twice, and beside memory the
host holds by several times (up to about 7 times beside 256 MiB held), as
none fails there for the garbage made while a collection marks the host's
heap, so run with two or more,
and on a loaded machine that gives the timer's thread no CPU while the
script runs, rarely, by up to about 1.4 times),
collects the heap near the budget, less often while
each collection finds the live heap no bigger, and takes the count no lower
than a 16th of the budget past the live heap, and while a step a check let
through holds a reservation, at the budget. Other parses' garbage and the
host's memory don't count against a parse, but a spread whose peak doesn't
fit beside the count fits only if the process's live heap leaves room for
it, so parses spreading big arrays side by side can fail each other
(`#959 <https://github.com/roc-ops/gottp/issues/959>`_). The User Guide's
Sandbox section lists what is counted and how, and what still passes it.

``ParseOptions.Context`` cancels a parse: once the context is done, the parse
stops at its next record, or in the macro call running then, and fails with
an error that matches ``gottp.ErrMacroLimit`` and the context's error
(``context.Canceled`` or ``context.DeadlineExceeded``):

.. code-block:: go

   ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
   defer cancel()
   _, err := compiled.Parse(inputs, nil, &gottp.ParseOptions{Context: ctx})
   if errors.Is(err, context.DeadlineExceeded) {
       // the parse ran past the caller's deadline
   }

Without ``Sandbox`` a macro that never finishes hangs the parse, as it hangs
Python TTP's. For template text from an untrusted source, compile with
``Sandbox``, or set the limits:

.. code-block:: go

   compiled, err := gottp.CompileTemplateWithOptions(text, &gottp.CompileOptions{
       MacroLimits: &gottp.MacroLimits{MaxSteps: 10_000_000, Timeout: 500 * time.Millisecond},
   })
   ...
   _, err = compiled.Parse(inputs, nil, nil)
   if errors.Is(err, gottp.ErrMacroLimit) {
       // a macro ran too long
   }

``MaxSteps``, ``Timeout`` and ``MaxDepth`` are per call, so a parse with many
records can take many times ``Timeout``; ``ParseSteps``, ``ParseTimeout`` and
the context bound the whole parse. With ``Sandbox``, ``MaxDepth`` turned off or
set above 3,000 is 3,000, the Sandbox's own limit: a recursion past it fails
with ``RecursionError`` (naming the Sandbox's limit, and matching
``gottp.ErrSandbox``) before Go's stack would end the process (a recursive
walk inside goja or go.starlark.net still can, for now: see the warning
below). goja's way back
out of a recursion through a built-in (a ``toString`` that calls ``String`` on
itself, a ``sort`` comparator) takes time that grows with the square of the
depth, about 0.25 s at 3,000 and 2.5 s at 10,000, so the limit is no higher. With
``ParseAlloc`` off too, the Sandbox's JavaScript checks still run, with no
budget (and cost what they do with one, about 0.3 ms a JavaScript macro call),
so its limit of 1,000 arrays joined inside each other still holds:
an array nested deeper, which goja's own joined, fails loudly, so an array
that holds itself fails well within the default ``Timeout``. Without
``Sandbox``, whatever the limits, the same 1,000 is gottp's limit
(`#970 <https://github.com/roc-ops/gottp/issues/970>`_): a join of an array
that holds itself fails the macro with ``RecursionError`` naming it, where
goja's own join overflowed Go's stack and ended the process. A JavaScript
block, or a string given to ``eval`` or ``Function``, nested about 100,000
brackets deep, or with about 200,000 names and operators in one chain that
goja's parser nests (one unbroken expression such as ``q+q+...q``, or a
chain of ``if``, ``else``, labels or loops), fails with an error naming gottp's limit (``JSSourceNest``,
matching ``gottp.ErrMacroLimit``), the block at the compile, with or
without ``Sandbox`` (`#975 <https://github.com/roc-ops/gottp/issues/975>`_):
goja's parser overflowed Go's stack at about 480,000. A source shorter than
100,000 bytes is not scanned for it. In a regular expression literal, its
depth counts as for ``JSRegexpNest`` below. For a source goja parses
without a syntax error, the scan never counts less than goja nests, however goja's lexer splits the source into tokens, for
every kind of nesting goja's parser and compiler recurse on (brackets,
regular expression literals, and chains of operators, unary operators,
arrows, ternaries, assignments, member accesses and calls, ``if``, ``else``,
labels and loops): where a ``/`` may start a regular expression or divide (after a ``}``, a keyword
used as a name, or a line break), or a ``}`` may close a block or a
template's ``${}``, it counts each reading at once and keeps the deepest.
A ``#!`` line at the very start of a source (an ``eval`` string's included)
is a comment, as goja reads it. A source the scan can't read past some byte
in any way goja's lexer may, which goja can't parse either, fails loudly
(``JavaScript source gottp can't read past byte N ...``, matching
``gottp.ErrMacroLimit``) rather than run unchecked. It can count more than
goja does, never less. In the real code measured it stays far under the
limit: 401 real JavaScript files of 100 KB to 9 MB that goja parses (bundles
and libraries, minified or not, 193 MB in all), each with and without a
leading ``#!`` line, count at most as much as 2,009 brackets, against the
limit of 100,000, and a 3 MB bundle of five libraries counts the same
however many copies of it follow each other. That covers the files measured
and the forms named here, not every source: a statement the scan reads more
than one way, repeated many thousands of times, can still add a little each
time (statements on lines of their own, back to back: ``{ a(); }`` adds
about 1 a line; ``{}/[)]/``, an empty block and then a regular expression,
about 2; ``while (a) { b(); }`` about 3; ``{}/a/`` and ``while (i < n)
i++;`` about 4; ``do a(); while (b)`` without a ``;`` about 5; ``while (a)
while (b) c();`` about 6; and ``while (q.length) q.shift()();`` about 7).
Any other statement in between resets the count, so only a crafted source
reaches the limit, with many thousands of them in a row: 60,000 lines of
``while (i < n) i++;`` are refused. ``var a = {} / 2`` runs as before, as do
long runs of statements
without semicolons that have a ``}`` and then a regular expression on the
next line, lookup tables of 25,000 ternaries (``x===1?"v1":...``), and long
runs of statements that divide bracketed operands (``h = Math.sqrt((a - b) /
c) / Math.cos((d - e) / f);``): a ``/`` after the ``)`` of a call or a
grouping is a division, never a regular expression. A source
with a syntax error isn't covered: see the known limits below. With or without ``Sandbox``, ``flat`` of
an array that holds itself, or of arrays nested more than 1,000 deep, fails
the macro with ``RecursionError`` (``arrays flattened 1000 deep``); a
pattern nested more than 250,000 deep (groups as JavaScript reads it, where a
class ends at its first ``]``; or classes subtracted from classes as
regexp2 reads it, counted exactly as regexp2's parser recurses, with the
``u`` flag and without it whatever the flags, as a RegExp made from another
with new flags compiles its source again under them, so classes
side by side, such as ``[!-[a]`` repeated, are two levels, not one per
``-[``) given to ``new RegExp``,
``RegExp``, ``compile``, ``match``, ``matchAll`` or ``search`` fails it with
an error naming ``JSRegexpNest``; ``JSON.parse`` of a text nested more
than 1,048,576 deep fails it with ``RecursionError``, as does a reviver
whose walk goes more than 1,048,576 levels deep (``JSON values revived``):
goja overflowed Go's stack on each. A block's top-level code is checked as
a macro's body is: what it gives ``eval``, ``Function`` or a ``RegExp``. With the memory checks (``Sandbox`` or ``ParseAlloc``),
``JSON.stringify`` of a value nested more than 1,000 deep fails with
``RecursionError`` (``values stringified 1000 deep``) too. Starlark checks ``MaxDepth`` and ``Timeout`` every few hundred
steps, so a recursion can go a little past ``MaxDepth``, and a call inside
one long built-in (sorting a huge list) stops only when the built-in returns;
a JavaScript call inside one long native function (a regular expression on a
huge string) stops only when that returns too. ``Timeout`` is wall-clock time,
so on a host busy with many parses at once a call can reach it sooner than
alone; ``MaxSteps`` counts steps, so it gives the same answer every time.
No limit bounds memory: ``"a" * 10**9`` runs, and ``s = s + s`` in a loop
doubles the string every few steps, long before ``MaxSteps``. Neither
go.starlark.net nor goja counts what a macro allocates, so run templates from
an untrusted source in a process with an OS memory limit (a cgroup,
``ulimit -v``, or ``GOMEMLIMIT`` with a watchdog that stops the process). A JavaScript block whose top-level code fails when the template's runtime
registers it (one of these limits, a thrown error such as a ``SyntaxError``,
or 2 s of running) fails every parse of the template with an error naming
the block and the cause (``<macro language="js"> block 1 of the template:
its top-level code failed, so its macros can't run: ...``), with or without
the Sandbox. Such a block was skipped, so a group that named one of its
macros parsed without it.

.. warning::

   **Known limits of v0.5.6: the Sandbox does not yet protect the host
   against these** (`#1001 <https://github.com/roc-ops/gottp/issues/1001>`_, planned for v0.6.0).
   goja and go.starlark.net walk these values recursively on Go's stack, so
   each can end the host process with a fatal Go stack overflow, with
   ``Sandbox`` on, at its default limits except as noted, as well as without it:

   * a JavaScript prototype chain a few million objects long (``Object.create``,
     ``Object.setPrototypeOf``, ``__proto__``, ``class extends``, ``new``),
     when a property it doesn't have is set or read, or an object at its end is
     converted to a string (5 million and a property set ended a process with
     Go's 1 GB stack);
   * a JavaScript Proxy of a Proxy … millions deep, or a chain that mixes
     Proxies and prototypes (with Go's 1 GB stack, a Proxy-only chain deep
     enough to overflow it takes longer to build than the default 2 s
     ``Timeout``, so it needs a longer ``Timeout`` or a smaller stack; a mixed
     chain is cheaper to build);
   * a JavaScript source with a syntax error (a block, or a string given to
     ``eval`` or ``Function``): the ``JSSourceNest`` scan's count is a bound
     only for a source goja parses, and goja's parser goes on past a syntax
     error and can nest deeper than the count there, so such a source of
     100,000 bytes or more can still overflow Go's stack before goja reports
     the error;
   * a host that lowers Go's stack limit: macros compile and run on the
     caller's goroutine, so their stack limit is the process's
     (``debug.SetMaxStack``, 1 GB by default on 64-bit systems), which
     neither gottp nor the Sandbox sets. The ``JSSourceNest`` scan, and its
     100,000-byte threshold below which a source isn't scanned, assume that
     default; with a lower limit, a source just under the threshold can still
     crash the process (a 99 KB chain of 33,000 arrow functions,
     ``a=>a=>…``, ends a process whose limit is 64 MB, and fails loudly at
     128 MB and above);
   * a Starlark tuple nested about 1.5 million deep (``a = (a,)`` in a loop,
     well within the default ``MaxSteps``) used as a dict key, put in a set, or
     given to ``str()``.

   And Starlark ``str()`` or ``repr()`` of a list or dict nested deeply runs to
   its end without checking ``Timeout``, in time that grows with the square of
   the depth (200,000 deep took 26 s with the default 2 s ``Timeout``). Until
   then, run templates from an untrusted source in a process whose loss the
   host can survive (a worker process), as well as with ``Sandbox``.

Macro Errors
------------

gottp handles a macro that can't run as Python TTP 0.10.1 does:

* **A name no macro defines** is skipped, and the data is kept. This holds for group, match variable, output and input macros, and in chains.
* **An error inside a macro** fails the parse, for every kind of macro. The one exception is a match variable macro that raises ``KeyError`` (in Starlark, ``d[k]`` or ``d.pop(k)`` on a missing key, ``popitem()`` on an empty dict, ``remove(x)`` on a set without ``x``, ``pop()`` on an empty set, or a missing key in ``"%(k)s" % d`` or ``"{k}".format()``): Python TTP's match functions catch a ``KeyError``, log it and keep the value, and gottp keeps the value too.
* **A name the macro uses but its block never defines** raises ``NameError`` whenever the macro evaluates it, as in Python, even in a truth test, a comparison or a plain assignment. The block's other macros still load and run. A name only another macro block defines is undefined here too, as each block runs with its own globals. If the block's top-level code evaluates such a name, for example in ``x = missing`` or a default argument, the template fails to load, as in TTP. Starlark lacks some Python built-ins even with the ones gottp adds, such as ``next`` and ``iter``, so a macro that calls one fails this way.
* **A block that doesn't compile** (a syntax error) is skipped with a compile warning, as Python TTP logs a ``SyntaxError`` and skips the block. The other blocks still load.
* **A block whose top-level code raises** fails the compile, as it fails Python TTP's template load.
* **A result that holds itself** (``d["self"] = d; return d``) fails the parse with an error that names the macro and matches ``gottp.ErrMacroCyclicResult`` (`#396 <https://github.com/roc-ops/gottp/issues/396>`_), in Starlark and JavaScript. Python TTP keeps such a dict, but a gottp result is plain Go data, which can't hold a cycle; gottp used to crash with a fatal stack overflow. A cycle in a value the macro doesn't return (it edits ``data`` and returns a new dict) is dropped with ``data``, as in TTP. A dict the records share (a lookup's result) that a Starlark macro makes hold itself (``d["x"]["self"] = d["x"]``) stays that way, as in TTP, so a macro that then returns a new dict or ``False`` parses as in TTP; the parse fails only when a result holds it: the record the macro returns, a record saved before, or one saved after.
* **A JavaScript engine panic**, where goja panics with a Go value rather than throwing (a pattern Go's regexp takes and regexp2 rejects, such as ``/[!-[a]/``, matched past the start or on a string that isn't ASCII), fails the macro call, or the parse of a block whose top-level code does it, with an error that names the macro or block and matches ``gottp.ErrMacroPanic``, even inside a ``try``. The host process goes on.
* **A result nested too deeply**, more than 1,000 dicts, lists, tuples, arrays or objects deep (``data`` itself counts), fails the macro with ``RecursionError: maximum recursion depth exceeded (gottp's limit: a macro's result nested 1000 deep, ResultNest)``, in Starlark and JavaScript, with or without ``Sandbox``, as Python TTP's ``json.dumps`` of one raises ``RecursionError``. gottp's conversion of one to Go overflowed Go's stack and ended the host process. A JavaScript ``Error``, ``RegExp`` or ``arguments`` object in a result converts as before, as a map of its own enumerable properties or a list.
* **An input macro that returns something other than the text** (a ``str``), ``True``, ``False`` or ``None`` fails the parse with the exception Python TTP raises when it parses that value as the text, such as ``TypeError: expected string or bytes-like object, got 'tuple'`` for ``return data, True`` (`#340 <https://github.com/roc-ops/gottp/issues/340>`_). gottp used to parse the value's text.
* **A malformed** ``macro()`` **call** fails the compile, as Python TTP raises ``TypeError``. Match variable, input and output ``macro()`` take exactly one name, positional or as ``macro_name=``, so ``macro()``, ``macro('a', 'b')`` and input or output ``macro=""`` and ``macro="a, b"`` are errors. A group ``macro()`` takes any number of names and no keywords.
* **Macro names are read as written**, never as template variables, so a ``<vars>`` entry or a recorded variable with the same name as a macro doesn't hide it. Only a ``chain`` name (group ``chain="name"`` or match variable ``chain('name')``) is looked up in the template variables, as in Python TTP.

A Starlark tuple a macro returns is a list in the results, as in Python TTP's JSON output. A match variable macro that returns a two-item tuple whose second item is a dict, ``(value, {"field": ...})``, sets the variable to ``value`` and adds the dict's fields to the match.

