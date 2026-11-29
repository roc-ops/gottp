Macro Tag
=========

Macro tag allows to define inline code that can be used to process results and extend GoTTP functionality. Macros have access to ``_ttp_`` dictionary containing all groups, match, inputs, outputs functions, variables, and lookup tables.

Macro Languages
---------------

GoTTP supports four macro approaches:

* **Starlark** (default) - Python-like syntax, safe and fast, with performance optimizations
* **JavaScript** - Using goja runtime
* **Python** - Optional, requires CGO and build tag
* **Native Go** - For maximum performance, programmatic registration only (not available in templates)

Specifying Macro Language
-------------------------

Use the ``language`` attribute to specify the macro language:

.. code-block:: xml

   <macro language="starlark">
   def process_data(data):
       return data.upper()
   </macro>

   <macro language="javascript">
   function processData(data) {
       return data.toUpperCase();
   }
   </macro>

   <macro language="python">
   def process_data(data):
       return data.upper()
   </macro>

_ttp_ Dictionary
----------------

The ``_ttp_`` dictionary provides access to:

* ``_ttp_["groups"]`` - All group results
* ``_ttp_["vars"]`` - Template variables
* ``_ttp_["lookups"]`` - Lookup tables
* ``_ttp_["inputs"]`` - Input functions
* ``_ttp_["outputs"]`` - Output functions
* ``_ttp_["match"]`` - Match functions
* ``_ttp_["global_vars"]`` - Global variables
* ``_ttp_["parser_object"]`` - Parser object with additional context

Using Macros in Groups
-----------------------

Macros can be referenced in group ``macro`` attribute:

.. code-block:: xml

   <macro language="starlark">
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

Macro Return Values
-------------------

Depending on data returned by macro function, GoTTP will behave differently:

* If macro returns ``True`` or ``False`` - Original data unchanged, macro handled as condition function, invalidating result on ``False`` and keeps processing result on ``True``
* If macro returns ``None``/``nil`` - Data processing continues, no additional logic associated
* If macro returns single item - That item replaces original data supplied to macro and processed further

**Example - Condition Macro:**

.. code-block:: xml

   <macro language="starlark">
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

   <macro language="starlark">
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

Starlark is the default macro language. It has Python-like syntax but is safer and faster.

**Example:**

.. code-block:: xml

   <macro language="starlark">
   def process_data(data):
       # Access _ttp_ context
       hostname = _ttp_["vars"].get("hostname", "unknown")
       data["hostname"] = hostname
       return data
   </macro>

**Python built-ins:** Starlark has most of Python's built-ins (``len``, ``str``, ``int``, ``float``, ``sorted``, ``min``, ``max``, ``abs``, ``any``, ``all``, ``zip``, ``enumerate`` and so on). gottp adds the common ones it lacks, with Python 3's behavior (#203):

* ``round(x)`` returns an int, rounding half to even (``round(2.5)`` is ``2``). ``round(x, n)`` returns a float for a float, rounded from its exact binary value as Python does (``round(2.675, 2)`` is ``2.67``), and an int for an int; a negative ``n`` rounds to tens, hundreds and so on.
* ``isinstance(x, T)``, where ``T`` is ``str``, ``int``, ``float``, ``bool``, ``list``, ``tuple``, ``dict``, ``set`` or ``bytes``, or a tuple of them. ``bool`` counts as ``int``, as in Python.
* ``sum(iterable, start=0)``, adding floats as Python 3.12 does (``sum([0.1] * 10)`` is ``1.0``).
* ``map(function, iterable, ...)`` and ``filter(function, iterable)``. These return a list where Python returns an iterator. A ``for`` loop, ``list()``, ``len()`` and indexing work the same, but the function runs on every item at once.
* ``divmod(a, b)`` and ``pow(base, exp[, mod])``.
* ``bin(n)``, ``oct(n)`` and ``hex(n)`` (#212).

Their errors are worded as Python's (``TypeError: type str doesn't define __round__ method``), except a wrong number of arguments, which Starlark reports in its own words. Known differences, all from Starlark's types:

* ``pow`` of a negative number to a fractional power raises ``ValueError``, because Starlark has no complex numbers. ``pow`` with a float uses Go's ``math.Pow``, which can differ from Python in the last bit or two.
* ``divmod`` returns a tuple, so storing its result in ``data`` gives a string until tuples are converted (#146); store ``list(divmod(a, b))`` meanwhile.
* ``isinstance(x, type(y))`` raises ``TypeError``, because Starlark's ``type()`` returns a string; use ``type(x) == type(y)``.

**Python syntax:** a ``<macro>`` block is Python in TTP, so gottp reads three things Starlark lacks as Python does, and a block that uses them runs instead of being skipped with a compile warning (#212):

* A generator expression that is a call's only argument, such as ``any(c.isdigit() for c in s)`` or ``sum(int(x) for x in parts)``, is run as a list comprehension (``any([...])``). The call gets the same items, all computed before it runs, so ``any`` and ``all`` don't stop at the first match (a difference only when an item's expression has side effects or raises).
* An escape Python doesn't know in a string, such as ``"\d+\.\S+"`` or a docstring with ``\S``, keeps its backslash, as in Python (which warns). ``"\xe9"`` and ``"\351"`` are ``é``, as in Python. Raw strings, comments and valid escapes are left alone. String prefixes are read as in Python: upper case (``R"\d"``, ``B"x"``, ``Rb"x"``), ``br"x"`` and ``u"x"``.
* A string is iterated by its characters: ``for c in s``, comprehensions, ``list(s)``, ``tuple(s)``, ``set(s)``, ``sorted(s)``, ``reversed(s)``, ``enumerate(s)``, ``zip(s, t)``, ``any(s)``, ``all(s)``, ``min(s)``, ``max(s)`` and ``sep.join(s)`` (Starlark raises ``string is not iterable``). A block that defines its own function or variable named ``list``, ``sorted`` and so on keeps it.

Line numbers in compile errors are the block's own. A column can be one or two characters further right than written, after a rewritten escape or a bracket added for a generator expression.

Python syntax that still doesn't compile, so the block is skipped with a compile warning as before (#228): a generator expression anywhere else (``g = (x for x in y)``, ``f(a, (x for x in y))``), f-strings, ``\N{name}`` escapes, implicit string concatenation (``"a" "b"``), ``import``, ``class``, ``try``, ``with`` and ``while``. A string is still not iterable when it is unpacked (``a, b = "ab"``, ``f(*s)``): the macro raises when it runs.

JavaScript Macros
-----------------

JavaScript macros use the goja runtime.

Numbers reach a JavaScript macro as JS numbers (float64). An integer beyond int64, such as one from a JSON ``<vars>`` or ``<lookup>`` (a ``*big.Int`` in gottp), and a ``uint64`` from ``to_int`` are numbers too, rounded to the nearest float64 beyond 2\*\*53, as such JSON ints were before gottp kept their digits. They are not BigInts, since JS arithmetic that mixes a BigInt and a number throws.

**Example:**

.. code-block:: xml

   <macro language="javascript">
   function processData(data) {
       // Access _ttp_ context
       var hostname = _ttp_["vars"]["hostname"] || "unknown";
       data["hostname"] = hostname;
       return data;
   }
   </macro>

Python Macros
-------------

Python macros require CGO and the ``python`` build tag:

.. code-block:: bash

   go build -tags python

**Example:**

.. code-block:: xml

   <macro language="python">
   def process_data(data):
       # Access _ttp_ context
       hostname = _ttp_["vars"].get("hostname", "unknown")
       data["hostname"] = hostname
       return data
   </macro>

Note: Python macro support requires Python 3.x development headers and may not be available on all platforms.

Native Go Macros
----------------

Native Go macros provide the best performance by avoiding data conversion overhead. They are registered programmatically and take precedence over language-based macros with the same name.

**Function Signature:**

.. code-block:: go

   type GoMacroFunc func(
       data map[string]interface{},
       args []string,
       kwargs map[string]interface{},
   ) (map[string]interface{}, bool, error)

**Example:**

.. code-block:: go

   import "github.com/roc-ops/gottp"

   // Register a native Go macro
   macroRegistry := gottp.GetMacroRegistry()
   macroRegistry.RegisterGoMacro("ds_bonded", func(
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
   })

   // Compile template that uses the macro
   compiled, _ := gottp.CompileTemplate(`
       <group name="show_cable_modem*" macro="ds_bonded">
       {{mac-address | MAC | mac_eui}} {{ip-address | IP }}
       {{us-intf}} {{ds-intf}} {{status}}
       </group>
   `)

**Performance Benefits:**

* **No data conversion**: Direct Go map operations, no Go ↔ Starlark/Python/JS conversion
* **No compilation overhead**: Pre-compiled Go functions
* **Priority**: Native Go macros take precedence over language-based macros with the same name
* **Performance**: Up to 1.56x faster than Starlark macros for macro-heavy templates

**Note:** Native Go macros are only available through programmatic registration. They cannot be defined in templates using the ``<macro>`` tag.

**Where a Go macro can run:** a Go macro takes a map, so it runs where the macro gets a dict:

* group macros (``macro=``, and ``macro()`` in ``chain=`` or ``functions=``);
* output macros on ``per_template`` results of named groups.

Anywhere else it is a parse error: on ``per_input`` output results, which are a list; on ``per_template`` results when the template has an anonymous group (a ``<group>`` without ``name``), which are also a list; and in match variable and input macros, which get a string. Use a custom function of that scope (``Functions.Output``, ``Functions.Match``, ``Functions.Input``) instead.

Macro Errors
------------

gottp handles a macro that can't run as Python TTP 0.10.1 does:

* **A name no macro defines** is skipped, and the data is kept. This holds for group, match variable, output and input macros, and in chains.
* **An error inside a macro** fails the parse, for every kind of macro. The one exception is a match variable macro that raises ``KeyError`` (in Starlark, ``d[k]`` or ``d.pop(k)`` on a missing key, ``popitem()`` on an empty dict, ``remove(x)`` on a set without ``x``, ``pop()`` on an empty set, or a missing key in ``"%(k)s" % d`` or ``"{k}".format()``): Python TTP's match functions catch a ``KeyError``, log it and keep the value, and gottp keeps the value too.
* **A name the macro uses but its block never defines** raises ``NameError`` whenever the macro evaluates it, as in Python, even in a truth test, a comparison or a plain assignment. The block's other macros still load and run. A name only another macro block defines is undefined here too, as each block runs with its own globals. If the block's top-level code evaluates such a name, for example in ``x = missing`` or a default argument, the template fails to load, as in TTP. Starlark lacks some Python built-ins even with the ones gottp adds, such as ``hex`` and ``next``, so a macro that calls one fails this way.
* **A block that doesn't compile** (a syntax error) is skipped with a compile warning, as Python TTP logs a ``SyntaxError`` and skips the block. The other blocks still load.
* **A block whose top-level code raises** fails the compile, as it fails Python TTP's template load.
* **A malformed** ``macro()`` **call** fails the compile, as Python TTP raises ``TypeError``. Match variable, input and output ``macro()`` take exactly one name, positional or as ``macro_name=``, so ``macro()``, ``macro('a', 'b')`` and input or output ``macro=""`` and ``macro="a, b"`` are errors. A group ``macro()`` takes any number of names and no keywords.
* **Macro names are read as written**, never as template variables, so a ``<vars>`` entry or a recorded variable with the same name as a macro doesn't hide it. Only a ``chain`` name (group ``chain="name"`` or match variable ``chain('name')``) is looked up in the template variables, as in Python TTP.

A Starlark tuple a macro returns is a list in the results, as in Python TTP's JSON output. A match variable macro that returns a two-item tuple whose second item is a dict, ``(value, {"field": ...})``, sets the variable to ``value`` and adds the dict's fields to the match.

