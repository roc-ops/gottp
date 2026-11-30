Functions
=========

GoTTP contains a set of match variable functions that can be applied to match results to transform them or validate and filter match results.

Function call syntax
--------------------

Match variable functions, group attributes and ``functions=``/``chain=``, input functions and output functions are all read the same way, as Python TTP 0.10.1 reads them (``ttp/utils/get_attributes.py``):

* A chain such as ``{{ name | contains("vlan") | upper }}`` is split on every ``|``, **including one inside quotes**. ``re("UP|DOWN")`` therefore becomes the two broken calls ``re("UP`` and ``DOWN")``, as in Python TTP, and gottp adds a compile warning (``GetWarnings()``) naming the variable and the broken-off pieces. To pass an argument that contains ``|``, define it in ``<vars>`` and pass the variable's name: ``re(UP_OR_DOWN)``.
* A call is ``name`` or ``name(arguments)``. The arguments are Python call arguments: positional values, then ``key=value`` keyword arguments. Each value is a Python literal: a string (with Python's escapes, ``r"..."`` raw strings, ``f"..."`` f-strings without replacement fields (``{{`` and ``}}`` are ``{`` and ``}``) and adjacent-string concatenation), an int, a float, ``True``/``False``/``None``, or a list, tuple or dict of literals. So ``re("\\d+")`` and ``re(r"\d+")`` are both the regex ``\d+``, and an ``=`` inside a quoted string is just a character: ``sformat("v={}")``.
* A bare word is its own text, so ``contains(vlan)`` is ``contains("vlan")``; ``true``, ``false`` and ``none`` in any case are ``True``, ``False`` and ``None``. A bare word is a Python name, so it may use any letters: ``contains(Москва)``. In a match variable or input function, a string argument that names a template variable is that variable's value. An output function, built-in or custom, gets the string as written, as in TTP.
* A group attribute is read as the call ``name(value)``: ``contains="ip, description"`` is ``contains(ip, description)``.
* An argument that isn't a literal is passed as its **raw text**, with a compile warning:

  * An unquoted word such as ``set(auto-decision)`` or ``exclude(-VM-)``, which Python TTP evaluates as an expression (``auto - decision``) and fails on. The warning suggests quoting it, ``set("auto-decision")``, which works in both. This is a gottp extension.
  * A Python expression such as ``set(1+2)``, ``x.upper()`` or an f-string with a replacement field (``f"{x}"``). Python TTP evaluates it; gottp doesn't, and passes the text ``"1+2"``.

* A bytes literal (``b"x"``) is a **compile error**: Python TTP passes bytes, which its functions, written for ``str``, reject (``re(b"\d+")`` raises ``TypeError``) or never match (`#217 <https://github.com/roc-ops/gottp/issues/217>`_).
* Broken call syntax is a **compile error**: an unterminated quote, unbalanced brackets, an empty argument (``f(a,,b)``), a positional argument after a keyword one, a repeated keyword, and ``macro()`` with a keyword argument or, on an output, without a name.
* In a match variable, a name that isn't a match function runs the value's own Python method of that name (see `Python type methods`_), as in Python TTP. A function name that is neither, in any scope, gives a compile warning, with up to three similar names (Python TTP's ``guess``), and is skipped when the template runs. A Python TTP function gottp doesn't implement (group ``lookup`` and ``str_to_unicode``; output ``validate``) is warned about as "not supported by gottp" instead, without suggestions, when it is called in ``functions=`` or ``chain=``; written as an attribute (``<group lookup="...">``, ``<output validate="x"/>``) it is skipped with no warning. A function passed only in ``ParseOptions.Functions`` is warned about too, since it isn't known at compile time; one passed in ``CompileOptions.Functions`` isn't.

Calls are read once, when the template compiles.

Arguments of a match function
-----------------------------

Python TTP calls a match function as ``func(data, *args, **kwargs)``, so its arguments are bound to the function's Python signature (``ttp/match/*.py``). gottp binds them the same way, once, when the template compiles (`#317 <https://github.com/roc-ops/gottp/issues/317>`_):

* A keyword argument works wherever a positional one does: ``item(item_index=0)``, ``resub(old="a", new="X")``, ``set(value="x")``.
* A call Python's binding rejects **fails the parse** with TTP's ``TypeError``, when a match reaches the call: an extra argument (``to_int(5)``: ``to_int() takes 1 positional argument but 2 were given``), an unknown keyword (``to_int(foo=1)``), a missing one (``join``, ``unrange("-")``) or one given twice. The message uses TTP's Python names: ``copy_func``, ``set_func``, ``raise_func``, ``sprint`` (``print``), ``dns_forward`` (``dns``), ``dns_reverse`` (``rdns``). As in TTP, a call after a condition that rejects the match, or on a line that never matches, doesn't raise.
* A keyword argument is never read as a template variable; only a positional string argument is (TTP's ``get_arg_from_vars``). ``append``, ``prepend``, ``cidr_match`` and ``resub`` look their argument up themselves, either way.
* A few argument types TTP's function can't use raise as in TTP: ``greaterthan(5)`` and ``lessthan(5)`` on a digit match (``AttributeError``), ``append(1)`` and ``prepend(1)`` on a string, ``truncate("1")``, and a ``resub`` count that isn't an int (``TypeError``). Other non-string arguments and values are tracked in `#326 <https://github.com/roc-ops/gottp/issues/326>`_.
* A function a ``CompileOptions`` or ``ParseOptions`` option overrides gets the call as written, unchecked.

Action Functions
----------------

Action functions transform match results into desired state.

.. list-table:: Action functions
   :widths: 15 85
   :header-rows: 1

   * - Name
     - Description
   * - ``join`` ✅
     - ``join(char)``: join a list of strings into a string with ``char``, as Python's ``char.join()``. A value that isn't a list is returned unchanged (``to_int | join(",")`` keeps the int), and a list item that isn't a string raises ``TypeError``, as in TTP. The argument is required, as in TTP: ``join`` alone raises ``TypeError``
   * - ``mac_eui`` ✅
     - Transform MAC address to EUI format (e.g., "00:07:11:22:7a:73")
   * - ``count`` ✅
     - ``count(var="name", globvar="name")``: add one to an input variable (``var``) or a variable kept across inputs (``globvar``) on every match, keeping the value. A ``<vars name>`` tag saves an input variable's total; a ``set()`` default naming it gets the total. A group reading a variable that ``count`` adds to (through a default, a match function argument or ``functions=``) can't be streamed; a ``count`` nobody reads can.
   * - ``record`` ✅
     - Save match result in template variable with given name
   * - ``set`` ✅
     - Set the variable to the given value. On a line of only ``set()`` variables it is a group default, which fills a record without the variable. On a line of text and ``set()`` variables it is set, and the line matches, only when the data line is the line's text, as in Python TTP. After a capturing variable gottp sets it whenever the line matches, where TTP never does, and gottp also matches the text and variables after it, where TTP's regex ends at the variable (gottp warns; see :doc:`../Differences from Python TTP`)
   * - ``lookup`` ✅
     - ``lookup(name, add_field="field")``: look the value up in a lookup table and replace it with the result, or add the result as ``field``. See :doc:`../Lookup Tables/Lookup Tables`
   * - ``to``
     - **gottp extension**, not a TTP function: ``to("int")``, ``"float"``, ``"str"`` or ``"bool"`` converts the value, and keeps it when it can't. Python TTP has no ``to``: it looks for a ``str.to`` method, finds none and keeps the text (``"12"``). Use ``to_int``, ``to_float`` or ``to_str`` in templates that must work in both
   * - ``to_list`` ✅
     - Convert value to list (wraps single value in list)
   * - ``to_str`` ✅
     - Convert value to string
   * - ``to_int`` ✅
     - Convert the value with Python's ``int()``: a sign, surrounding whitespace, ``"1_000"`` and Unicode decimal digits (``"٣"`` is ``3``) are read, a float is truncated, a bool is ``0`` or ``1``, and there is no size limit (``99999999999999999999`` stays an int). A value ``int()`` can't read (``"1.5"``, ``"0x10"``) is kept; a list or ``None`` raises ``TypeError``, as in TTP. In Go an int is an ``int64``, a ``uint64`` up to 2**64-1 and a ``*big.Int`` past that
   * - ``to_float`` ✅
     - Convert the value with Python's ``float()``: a sign, surrounding whitespace, a fraction and an exponent, ``"1_000.5"``, Unicode decimal digits, ``inf``, ``infinity`` and ``nan`` are read. Text ``float()`` can't read (``"abc"``, ``"0x10"``, ``"6.1.2"``) raises ``ValueError``, which fails the parse, as in TTP (`#318 <https://github.com/roc-ops/gottp/issues/318>`_); ``None`` or a list (``TypeError``, which TTP catches) is kept
   * - ``to_ip`` ✅
     - ``ipaddress.ip_address`` of the value or, for text with a ``/`` or a space, ``ip_interface`` of it with the space read as ``/``: ``"10.0.0.1 255.255.255.0"`` is ``10.0.0.1/24`` (`#92 <https://github.com/roc-ops/gottp/issues/92>`_). ``to_ip("ipv4")`` and ``to_ip("ipv6")`` accept only that version. gottp holds the result as its ``str()``, ``"10.0.0.1"`` or ``"10.0.0.1/24"``, so the ``ipaddress`` attributes TTP reads after it (``network``, ``version``, ...) aren't there (`#324 <https://github.com/roc-ops/gottp/issues/324>`_). Text that isn't an address raises ``ValueError``, which fails the parse, as in TTP
   * - ``item`` ✅
     - Return item at given index of list or dict key
   * - ``let`` ✅
     - ``let(value)`` replaces the match result with ``value``; ``let("name", value)`` keeps it and adds the field ``name``. Values keep their Python types (``let("a", 5)`` is an int, ``let("a", "5")`` a string) and aren't read as template variables, as in TTP. The field is added after the variable's own value, as TTP's ``new_field`` is
   * - ``void`` ✅
     - Discards the line's whole match, as a failing condition does, as in TTP (`#248 <https://github.com/roc-ops/gottp/issues/248>`_)
   * - ``joinmatches`` ✅
     - ``joinmatches(char)``: join the values of every data line this template line matches within one record. Strings are joined with ``char`` (default ``\n``), lists are extended, and other values (``to_int | joinmatches``) become a list
   * - ``sformat`` ✅
     - Format string using format specifiers (similar to Python str.format)
   * - ``resub`` ✅
     - ``resub(old, new, count=1)``: Python's ``re.sub``. It replaces the first match by default. The replacement uses Python's syntax (``\1``, ``\g<name>``; ``$`` is a plain character). ``old`` can name a template variable: its value is matched as plain text (``re.escape``), as in TTP
   * - ``prepend`` ✅
     - Prepend provided string at the beginning of match result
   * - ``append`` ✅
     - Append provided string to the end of match result
   * - ``copy`` ✅
     - ``copy("name")`` adds the field ``name`` with a copy of the value at that point of the chain: ``{{ last | copy("ip") | split(".") | item(-1) }}`` keeps the whole address in ``ip``
   * - ``raise`` ✅
     - ``raise(message="")`` raises ``RuntimeError(message)``, which fails the parse, as in TTP
   * - ``default`` ✅
     - Default value for a record without the variable. A matched value is kept, also an empty one, as in TTP. A ``default()`` variable without a regex of its own matches a missing last column, which takes the default; several such variables at the end of a line fill from the right when fewer values are there (gottp extension, #64; see :doc:`../Differences from Python TTP`)
   * - ``unrange`` ✅
     - Expand range notation into a joined string (e.g., ``unrange("-", ",")`` on "1-3,5" -> "1,2,3,5")
   * - ``uptimeparse`` ✅
     - Parse uptime string and convert to seconds
   * - ``truncate`` ✅
     - ``truncate(n)``: keep the first ``n`` words of the value split on spaces, when it has that many (a negative ``n`` drops words from the end), as in TTP. ``truncate("1")`` raises ``TypeError``
   * - ``to_cidr`` ✅
     - Transform netmask to CIDR notation (e.g., "255.255.255.0" -> the integer 24)
   * - ``replaceall`` ✅
     - Run string replace for all given value pairs (old1, new1, old2, new2, ...)
   * - ``resuball`` ✅
     - ``resuball(new, old1, old2, ...)``: replace every match of each regex with ``new``, as TTP does; with one argument it is a regex replaced with ``""``. An argument naming a template variable is, as in TTP: a string, matched as plain text; a list, of regexes (items that aren't strings are skipped); a dict, of replacements to a regex or a list of regexes. gottp doesn't keep a dict's order, so it fails the parse when the dict's replacements can interact and their order may change the result (`#336 <https://github.com/roc-ops/gottp/issues/336>`_)
   * - ``rlookup`` ✅
     - Reverse lookup table (find key by value)
   * - ``to_net`` ✅
     - Transform to IP network object (CIDR notation)
   * - ``print`` ✅
     - Print match result to terminal (for debugging)
   * - ``ip_info`` ✅
     - Replace an IP address or prefix with a dict of facts about it (version, network, netmask, ...)
   * - ``dns``, ``rdns`` ✅
     - DNS forward and reverse lookups; they need network access
   * - ``geoip_lookup``
     - A placeholder: gives empty fields for every IP, with or without a database, and turns the value into a dict (into an empty string for a single field name, such as ``geoip_lookup("city")``). TTP leaves the value unchanged without a database
   * - ``gpvlookup`` ✅
     - Glob-pattern lookup in a lookup table
   * - ``to_unicode`` ✅
     - No-op: Go strings are already Unicode
   * - ``macro`` ✅
     - Run match result against macro function
   * - ``chain`` ✅
     - Add functions from a variable defined in ``<vars>`` during compilation. If the variable is missing, ``GetWarnings()`` reports the skipped chain. Unlike group ``chain=``, a match-variable chain cannot use a variable supplied only at parse time.

Condition Functions
-------------------

Condition functions perform checks with match results and return True or False.

.. list-table:: Condition functions
   :widths: 15 85
   :header-rows: 1

   * - Name
     - Description
   * - ``equal`` ✅
     - Check if match is equal to provided value
   * - ``notequal`` ✅
     - Check if match is not equal to provided value
   * - ``startswith_re`` ✅
     - Check if match starts with certain string using regular expression
   * - ``endswith_re`` ✅
     - Check if match ends with certain string using regular expression
   * - ``notstartswith``
     - **gottp extension**: check if match does not start with certain string
   * - ``notstartswith_re`` ✅
     - Check if match does not start with certain string using regular expression
   * - ``notendswith``
     - **gottp extension**: check if match does not end with certain string
   * - ``notendswith_re`` ✅
     - Check if match does not end with certain string using regular expression
   * - ``contains`` ✅
     - ``contains(pattern, ...)``: keep the match when it contains any of the strings; with none, the match is dropped, as in TTP
   * - ``contains_re`` ✅
     - Check if match contains certain string using regular expression
   * - ``exclude`` ✅
     - Check if match does not contain certain string
   * - ``exclude_re`` ✅
     - Check if match does not contain certain string using regular expression
   * - ``isdigit`` ✅
     - Check if match, without leading and trailing whitespace, is a digit string: Python's ``str.isdigit()``, so Unicode digits such as ``²`` or ``٣`` count too
   * - ``notdigit`` ✅
     - Check if match is not digit string (the opposite of ``isdigit``)
   * - ``greaterthan`` ✅
     - ``greaterthan(value)``: keep the match when it and ``value``, stripped, are digits (``str.isdigit()``, Unicode digits too) and ``int(match) > int(value)``. ``-5``, ``+5``, ``1.5`` and ``1e1`` aren't digits, so they never pass, as in TTP. A match that isn't a string (``to_int | greaterthan("2")``) raises ``AttributeError``, as in TTP
   * - ``lessthan`` ✅
     - ``lessthan(value)``: as ``greaterthan``, with ``int(match) < int(value)``
   * - ``is_ip`` ✅
     - Keep the match when ``to_ip`` reads it: an IPv4 or IPv6 address or interface (`#290 <https://github.com/roc-ops/gottp/issues/290>`_); ``is_ip("ipv4")`` and ``is_ip("ipv6")`` limit it to that version
   * - ``cidr_match`` ✅
     - Check if an IPv4 address is in the given prefix. Text that isn't an IP address is kept, as in TTP; IPv6 and overlapping networks aren't checked yet (`#325 <https://github.com/roc-ops/gottp/issues/325>`_)

Python type methods
-------------------

When a match variable function isn't a match function (and isn't a custom function from ``CompileOptions`` or ``ParseOptions``), Python TTP 0.10.1 calls the value's own method or attribute of that name (``getattr(data, name)``, ``ttp.py:2464``). gottp does the same, with Go ports of **Python 3.12's** methods of the value's type:

* A **True or False result is a filter**: ``{{ name | isalpha }}`` drops the match when the value isn't all letters. Any other result **replaces the value**: ``{{ v | find("2") }}`` saves an int, ``{{ v | partition(",") }}`` a list (a tuple is a list).
* The arguments are the call's Python values, as TTP passes them (a template variable's name isn't replaced by its value here).
* A name the value's type doesn't have (``{{ v | to_int | upper }}``) is Python's ``AttributeError``, which TTP logs and skips: the **value is kept**.
* **Any other exception fails the parse**, as it fails Python TTP's: ``index("z")`` when there is no ``z`` (``ValueError``), ``center("a")`` (``TypeError``), ``"{}-{}" | format("x")`` (``IndexError``). ``Parse`` returns an error naming the variable, the call and the exception. Only a line Python TTP runs the method on counts: TTP runs a group's other lines only from its first start line on, and not at all if no line matches the start line, its lines other than ``_end_`` lines only up to the last ``_end_`` line, and a child group's lines only inside its parent's match. A raise on any other line fails neither engine's parse.
* Methods follow **Python 3.12**, Unicode 15.0.0 included: ``upper("straße")`` is ``STRASSE``, ``title`` capitalizes after any uncased character (``they're`` is ``They'Re``), a final ``Σ`` lowercases to ``ς``, the ``is*`` tests and the whitespace that ``split()`` and ``strip()`` remove are Python's character classes.
* A name that is a TTP match function wins, as in TTP: ``count``, ``copy``, ``join``, ``isdigit`` and ``append`` are TTP's functions, not the methods.

The value's type is its Go form: ``str`` is a string, ``int`` is an int (``to_int``), ``float`` a float64 (``to_float``), ``list`` a list (``split``), ``dict`` a map (``ip_info``) and ``bool`` a bool, which has int's methods, as in Python.

.. list-table:: Ported methods and attributes
   :widths: 15 85
   :header-rows: 1

   * - Type
     - Names
   * - ``str``
     - ``capitalize``, ``casefold``, ``center``, ``count``, ``endswith``, ``expandtabs``, ``find``, ``format``, ``format_map``, ``index``, ``isalnum``, ``isalpha``, ``isascii``, ``isdecimal``, ``isdigit``, ``isidentifier``, ``islower``, ``isnumeric``, ``isprintable``, ``isspace``, ``istitle``, ``isupper``, ``join``, ``ljust``, ``lower``, ``lstrip``, ``maketrans``, ``partition``, ``removeprefix``, ``removesuffix``, ``replace``, ``rfind``, ``rindex``, ``rjust``, ``rpartition``, ``rsplit``, ``rstrip``, ``split``, ``splitlines``, ``startswith``, ``strip``, ``swapcase``, ``title``, ``translate``, ``upper``, ``zfill``
   * - ``int``, ``bool``
     - ``as_integer_ratio``, ``bit_count``, ``bit_length``, ``conjugate``, ``is_integer``; attributes ``real``, ``imag``, ``numerator``, ``denominator``
   * - ``float``
     - ``as_integer_ratio``, ``conjugate``, ``hex``, ``is_integer``; attributes ``real``, ``imag``
   * - ``list``
     - ``count``, ``copy``, ``index``
   * - ``dict``
     - ``copy``, ``get``, ``items``, ``keys``, ``values``

``upper``, ``lower``, ``strip``, ``lstrip``, ``rstrip``, ``split``, ``replace``, ``startswith`` and ``endswith`` are not TTP match functions, so they are these methods. gottp used to have its own versions, which differed from Python: ``split`` trimmed each part and split on ``,`` by default (Python splits on whitespace), ``replace`` ignored its count, ``startswith``/``endswith`` took no tuple or start/end, ``strip`` treated ``None`` as the characters ``N``, ``o``, ``n``, ``e``, ``upper``/``lower`` used Go's simple case mappings (``ß`` stayed ``ß``) and all of them turned a number into a string first, where Python keeps the value.

Not ported, with a compile warning (``GetWarnings()``), and the value is kept:

* Methods that change the value in place: list ``clear``, ``extend``, ``insert``, ``pop``, ``remove``, ``reverse``, ``sort``; dict ``clear``, ``pop``, ``popitem``, ``setdefault``, ``update``. They return ``None``, which Python TTP saves as the value; gottp keeps the value instead.
* Methods whose result has no JSON form: ``str.encode`` and ``int.to_bytes`` (bytes), and the class methods ``int.from_bytes``, ``float.fromhex`` and ``dict.fromkeys``.

Differences from Python TTP (see also ``test/comparison/KNOWN_DIFFERENCES.md``):

* ``keys``, ``values`` and ``items`` give lists (``items`` as ``[key, value]`` lists) in key order, since gottp's maps keep no order. Python TTP saves the view object itself, which its JSON and YAML outputs can't write.
* ``get(x)`` in Python TTP is read as ``re(x)``, a regex for the variable (TTP's pattern lookup finds its own ``get`` function), so ``dict.get`` is never reached there. gottp runs ``dict.get``.
* A dict literal's keys are strings in gottp, so ``translate({97: "x"})`` looks up ``"97"``, and ``get(1)`` finds nothing.

Patterns are not functions
--------------------------

``IP``, ``MAC``, ``WORD`` and the other names on :doc:`Patterns` set the
variable's regex. In a chain they are patterns, not functions:
``{{ x | IP }}`` matches only an IPv4 address.

Usage Examples
--------------

**Basic String Functions**

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface | upper | strip }}
    description {{ description | lower }}
   </group>

**Type Conversion**

.. code-block:: xml

   <group name="stats">
   packets: {{ packets | to_int }}
   rate: {{ rate | to_float }}
   </group>

**Conditional Functions**

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface | contains("Ethernet") }}
    ip address {{ ip }}
   </group>

**Function Chaining**

.. code-block:: xml

   <group name="data">
   value: {{ value | strip | split(",") | join(":") }}
   </group>

**Record and Set**

``record`` saves a value in a template variable; a ``set()`` line on its own
reads it back as a default for later records:

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
    vrf {{ vrf | record("last_vrf") }}
    ip address {{ ip }}
    {{ vrf_seen | set("last_vrf") }}
   </group>

On ``interface Gi1`` / `` vrf A`` / `` ip address 1.1.1.1`` /
``interface Gi2`` / `` ip address 2.2.2.2`` both records get
``"vrf_seen": "A"``, in TTP and gottp.

**Lookup**

.. code-block:: xml

   <lookup name="ip_table" load="json">
   {"1.1.1.1": "host1", "2.2.2.2": "host2"}
   </lookup>

   <group name="interfaces">
   interface {{ interface }}
    ip address {{ ip | lookup("ip_table", add_field="hostname") }}
   </group>

**Join Matches**

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
    switchport trunk allowed vlan add {{ vlans | joinmatches(",") }}
   </group>

Two ``switchport`` lines ``10,20`` and ``30`` give ``"vlans": "10,20,30"``.

**Unrange**

.. code-block:: xml

   <group name="vlans">
   vlans {{ vlan_range | unrange("-", ",") }}
   </group>

``vlans 1-3,5`` gives ``"vlan_range": "1,2,3,5"``.

Function Arguments
------------------

Functions can accept positional and keyword arguments:

**Positional Arguments**

.. code-block:: xml

   {{ value | split(",") }}
   {{ value | replace("old", "new") }}

**Keyword Arguments** (where supported)

.. code-block:: xml

   {{ value | unrange(rangechar="-", joinchar=",") }}

Note: Keyword argument support varies by function. Check function documentation for details.

