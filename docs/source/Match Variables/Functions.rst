Functions
=========

GoTTP contains a set of match variable functions that can be applied to match results to transform them or validate and filter match results.

Function call syntax
--------------------

Match variable functions, group attributes and ``functions=``/``chain=``, input functions and output functions are all read the same way, as Python TTP 0.10.1 reads them (``ttp/utils/get_attributes.py``):

* A chain such as ``{{ name | contains("vlan") | upper }}`` is split on every ``|``, **including one inside quotes**. ``re("UP|DOWN")`` therefore becomes the two broken calls ``re("UP`` and ``DOWN")``, as in Python TTP, and gottp adds a compile warning (``GetWarnings()``) naming the variable and the broken-off pieces. To pass an argument that contains ``|``, define it in ``<vars>`` and pass the variable's name: ``re(UP_OR_DOWN)``.
* A call is ``name`` or ``name(arguments)``. The arguments are Python call arguments: positional values, then ``key=value`` keyword arguments. Each value is a Python literal: a string (with Python's escapes, ``r"..."`` raw strings, ``f"..."`` f-strings without replacement fields (``{{`` and ``}}`` are ``{`` and ``}``) and adjacent-string concatenation), an int, a float, ``True``/``False``/``None``, or a list, tuple or dict of literals. So ``re("\\d+")`` and ``re(r"\d+")`` are both the regex ``\d+``, and an ``=`` inside a quoted string is just a character: ``sformat("v={}")``.
* A bare word is its own text, so ``contains(vlan)`` is ``contains("vlan")``; ``true``, ``false`` and ``none`` in any case are ``True``, ``False`` and ``None``. A bare word is a Python name, so it may use any letters: ``contains(Москва)``. In an input function, a string argument that names a template variable is that variable's value. In a match variable, only the TTP functions that read it so do (see `Arguments of a match function`_). An output function, built-in or custom, gets the string as written, as in TTP.
* A group attribute is read as the call ``name(value)``: ``contains="ip, description"`` is ``contains(ip, description)``.
* An argument that is a **Python expression** is evaluated, as Python TTP evaluates it (`#272 <https://github.com/roc-ops/gottp/issues/272>`_): ``set(1+2)`` sets ``3``, ``replace("a", "b"*2)`` replaces with ``"bb"``, ``prepend(f"{'ab'.upper()}-")`` prepends ``"AB-"``. gottp evaluates literals, names (each its own text), f-strings, lists, tuples and dicts with ``*`` and ``**`` unpacking, arithmetic, bitwise, boolean and comparison operators, conditional expressions (``a if c else b``), subscripts and slices, and str methods, with Python 3.12's semantics. An expression outside that (a lambda, a comprehension, a set, ``re``, a method of a value that isn't a str) is a **compile error** that says what gottp doesn't evaluate, and so is an expression Python fails on (``1/0``, ``1 in 2``), as Python TTP exits on it. An argument that is itself a set display, such as an unquoted format string (``sformat({x}, y)``), keeps its text with a compile warning, as before.
* An unquoted word such as ``set(auto-decision)`` or ``exclude(-VM-)``, which Python TTP evaluates as an expression (``auto - decision``) and fails on, is passed as its **raw text**, with a compile warning that suggests quoting it, ``set("auto-decision")``, which works in both. This is a gottp extension. An expression is not such a word, even with names in it: ``set(-x)``, ``set(x - 1)`` and ``set(None + 1)`` fail the compile, as Python TTP fails on them.

* A bytes literal (``b"x"``) is a **compile error**: Python TTP passes bytes, which its functions, written for ``str``, reject (``re(b"\d+")`` raises ``TypeError``) or never match (`#217 <https://github.com/roc-ops/gottp/issues/217>`_).
* Broken call syntax is a **compile error**: an unterminated quote, unbalanced brackets, an empty argument (``f(a,,b)``), a positional argument after a keyword one, a repeated keyword, and ``macro()`` with a keyword argument or, on an output, without a name.
* In a match variable, a name that isn't a match function runs the value's own Python method of that name (see `Python type methods`_), as in Python TTP. A function name that is neither, in any scope, gives a compile warning, with up to three similar names (Python TTP's ``guess``), and is skipped when the template runs. A Python TTP function gottp doesn't implement (group ``lookup`` and ``str_to_unicode``; output ``validate``) is warned about as "not supported by gottp" instead, without suggestions, when it is called in ``functions=`` or ``chain=``; written as an attribute (``<group lookup="...">``, ``<output validate="x"/>``) it is skipped with no warning. A function passed only in ``ParseOptions.Functions`` is warned about too, since it isn't known at compile time; one passed in ``CompileOptions.Functions`` isn't.

Calls are read once, when the template compiles.

Arguments of a match function
-----------------------------

Python TTP calls a match function as ``func(data, *args, **kwargs)``, so its arguments are bound to the function's Python signature (``ttp/match/*.py``). gottp binds them the same way, once, when the template compiles (`#317 <https://github.com/roc-ops/gottp/issues/317>`_):

* A keyword argument works wherever a positional one does: ``item(item_index=0)``, ``resub(old="a", new="X")``, ``set(value="x")``.
* A call Python's binding rejects **fails the parse** with TTP's ``TypeError``, when a match reaches the call: an extra argument (``to_int(5)``: ``to_int() takes 1 positional argument but 2 were given``), an unknown keyword (``to_int(foo=1)``), a missing one (``join``, ``unrange("-")``) or one given twice. The message uses TTP's Python names: ``copy_func``, ``set_func``, ``raise_func``, ``sprint`` (``print``), ``dns_forward`` (``dns``), ``dns_reverse`` (``rdns``). As in TTP, a call after a condition that rejects the match, or on a line that never matches, doesn't raise.
* A positional string argument that names a template variable is that variable's value only for the functions TTP reads it so for (its ``get_arg_from_vars``): ``contains``, ``contains_re``, ``exclude``, ``exclude_re``, ``startswith_re``, ``endswith_re``, ``notstartswith_re``, ``notendswith_re``, ``equal``, ``notequal`` and ``sformat`` (`#327 <https://github.com/roc-ops/gottp/issues/327>`_). The value is the variable's own, so a list stays a list (``contains(L)`` raises ``TypeError``, as in TTP). ``append``, ``prepend``, ``cidr_match``, ``resub``, ``resuball``, ``replaceall`` and ``set`` look their argument up themselves, as TTP's do (``replaceall`` and ``resuball`` only a list or dict variable, ``resub`` and ``resuball`` also a string one). Any other function reads the argument as text, as in TTP: with ``<vars>`` ``V = "-"``, ``unrange(V, ",")`` uses the text ``V`` and ``item(N)`` raises ``ValueError``; gottp before v0.3 read the variable's value, and now warns at compile time (``GetWarnings()``). **gottp extension:** ``greaterthan``, ``lessthan`` and the table name of ``lookup``, ``rlookup`` and ``gpvlookup`` still read a variable's value, where TTP's reading drops the match or finds no table. A keyword argument is never read as a template variable, as in TTP.
* A value or an argument that isn't a string is handled as TTP's Python function handles it (`#326 <https://github.com/roc-ops/gottp/issues/326>`_): an int after ``to_int``, a float after ``to_float``, a list after ``to_list``, an ``ipaddress`` object after ``to_ip`` or ``to_net``, and an int, ``None``, list or dict argument. Where Python raises, the parse fails with TTP's exception: ``to_int | contains("1")`` (``TypeError: argument of type 'int' is not iterable``), ``exclude(1)``, ``contains_re(1)``, ``sformat(1)``, ``item("x")``, ``to_int | uptimeparse``, ``resub(1, "X")``, ``to_list | isdigit``, and a list or dict argument of the functions above that read a variable (``equal([1])``: ``TypeError: unhashable type: 'list'``; TTP raises this when it loads the template, gottp when a match reaches the call). Where Python gives a result, gottp gives the same one: ``to_int | append("x")`` keeps the int, ``to_list | append(1)`` adds the int to the list, ``to_list | to_str`` is ``"['3']"``, ``to_float | to_str`` is ``"3.0"``, ``to_list | to_list`` nests the list, ``item(1.5)`` is ``item(1)``, and ``to_int | cidr_match(...)`` keeps the int unchecked. ``greaterthan(5)`` and ``lessthan(5)`` on a digit match (``AttributeError``), ``append(1)`` and ``prepend(1)`` on a string, ``truncate("1")`` and a ``resub`` count that isn't an int (``TypeError``) raise too.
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
     - Transform MAC address to EUI format (e.g., "00:07:11:22:7a:73"), as TTP's: remove ``.``, ``:`` and ``-``, lowercase, pad with ``0`` to 12 characters and join in pairs with ``:``. A value that isn't then letters and digits (one with spaces, an empty one) is kept as it is; the value isn't stripped
   * - ``count`` ✅
     - ``count(var="name", globvar="name")``: add one to an input variable (``var``) or a variable kept across inputs (``globvar``) on every match, keeping the value. A ``<vars name>`` tag saves an input variable's total; a ``set()`` default naming it gets the total. A group reading a variable that ``count`` adds to (through a default, a match function argument or ``functions=``) can't be streamed; a ``count`` nobody reads can.
   * - ``record`` ✅
     - Save match result in template variable with given name
   * - ``set`` ✅
     - Set the variable to the given value. On a line of only ``set()`` variables it is a group default, which fills a record without the variable; its value must be a positional argument (``set(value="x")`` there fails the compile with TTP's ``IndexError``, `#329 <https://github.com/roc-ops/gottp/issues/329>`_). On a line of text and ``set()`` variables it is set, and the line matches, only when the data line is the line's text, as in Python TTP, and the functions after ``set()`` run on the value it sets (``foo {{ y | set("10") | to_int }}`` gives ``10``; a filter that fails drops the line, `#380 <https://github.com/roc-ops/gottp/issues/380>`_); the functions before ``set()`` run on the matched line, and one that changes its text, or a second ``set()``, drops the line, as TTP's ``set_func`` checks the text that reaches it (``foo {{ y | upper | set("abc") }}`` matches no ``foo``, `#394 <https://github.com/roc-ops/gottp/issues/394>`_). After a capturing variable gottp sets it whenever the line matches, where TTP never does (a call TTP's ``set()`` would reject there is skipped, with a warning, `#352 <https://github.com/roc-ops/gottp/issues/352>`_), and gottp also matches the text and variables after it, where TTP's regex ends at the variable (gottp warns; see :doc:`../Differences from Python TTP`); on those lines the functions after ``set()`` run on its value too, and a filter that rejects it leaves only the variable out, keeping the line's other values (`#154 <https://github.com/roc-ops/gottp/issues/154>`_). A ``default()`` after ``set()`` keeps the set value, an empty one too
   * - ``lookup`` ✅
     - ``lookup(name, add_field="field")``: look the value up in a lookup table and replace it with the result, or add the result as ``field``. See :doc:`../Lookup Tables/Lookup Tables`
   * - ``to``
     - **gottp extension**, not a TTP function: ``to("int")``, ``"float"``, ``"str"`` or ``"bool"`` converts the value, and keeps it when it can't. Python TTP has no ``to``: it looks for a ``str.to`` method, finds none and keeps the text (``"12"``). Use ``to_int``, ``to_float`` or ``to_str`` in templates that must work in both
   * - ``to_list`` ✅
     - ``[value]``, as TTP's ``to_list``: a list becomes a list holding it
   * - ``to_str`` ✅
     - Python's ``str()`` of the value: ``to_float | to_str`` is ``"3.0"``, ``to_list | to_str`` is ``"['3']"``
   * - ``to_int`` ✅
     - Convert the value with Python's ``int()``: a sign, surrounding whitespace, ``"1_000"`` and Unicode decimal digits (``"٣"`` is ``3``) are read, a float is truncated, a bool is ``0`` or ``1``, and there is no size limit (``99999999999999999999`` stays an int). A value ``int()`` can't read (``"1.5"``, ``"0x10"``) is kept; a list or ``None`` raises ``TypeError``, as in TTP. In Go an int is an ``int64``, a ``uint64`` up to 2**64-1 and a ``*big.Int`` past that
   * - ``to_float`` ✅
     - Convert the value with Python's ``float()``: a sign, surrounding whitespace, a fraction and an exponent, ``"1_000.5"``, Unicode decimal digits, ``inf``, ``infinity`` and ``nan`` are read. Text ``float()`` can't read (``"abc"``, ``"0x10"``, ``"6.1.2"``) raises ``ValueError``, which fails the parse, as in TTP (`#318 <https://github.com/roc-ops/gottp/issues/318>`_); ``None`` or a list (``TypeError``, which TTP catches) is kept
   * - ``to_ip`` ✅
     - ``ipaddress.ip_address`` of the value or, for text with a ``/`` or a space, ``ip_interface`` of it with the space read as ``/``: ``"10.0.0.1 255.255.255.0"`` is ``10.0.0.1/24`` (`#92 <https://github.com/roc-ops/gottp/issues/92>`_). ``to_ip("ipv4")`` and ``to_ip("ipv6")`` accept only that version, with Python's ``AddressValueError`` (``Expected 4 octets in 'abc'``). The result is an ``ipaddress`` object, as in TTP, so the functions after it read its attributes: ``{{ v | PHRASE | to_ip | network | to_str }}`` gives ``"10.0.0.0/24"`` for ``10.0.0.1 255.255.255.0`` (see `ipaddress objects`_, `#324 <https://github.com/roc-ops/gottp/issues/324>`_). Once the variable's functions are done, gottp keeps the object as its ``str()``, ``"10.0.0.1"`` or ``"10.0.0.1/24"``, the text TTP's JSON and YAML outputs print. Text that isn't an address raises ``ValueError``, which fails the parse, as in TTP
   * - ``item`` ✅
     - ``item(index)``: the item of a list, or the character of a string, at ``int(index)``; past the end it is the last one and before the start the first one, as in TTP. ``item("x")`` raises ``ValueError``, and a value without a length (an int) ``TypeError``, as in TTP; a dict is kept
   * - ``let`` ✅
     - ``let(value)`` replaces the match result with ``value``; ``let("name", value)`` keeps it and adds the field ``name``. Values keep their Python types (``let("a", 5)`` is an int, ``let("a", "5")`` a string) and aren't read as template variables, as in TTP. The field is added after the variable's own value, as TTP's ``new_field`` is
   * - ``void`` ✅
     - Discards the line's whole match, as a failing condition does, as in TTP (`#248 <https://github.com/roc-ops/gottp/issues/248>`_)
   * - ``joinmatches`` ✅
     - ``joinmatches(char)``: join the values of every data line this template line matches within one record. Strings are joined with ``char`` (default ``\n``), lists are extended, and other values (``to_int | joinmatches``) become a list
   * - ``sformat`` ✅
     - ``sformat(string)``: Python's ``string.format(value)``, so ``{}``, ``{0}``, ``{0[1]}``, format specs (``{:>5}``, ``{:,}`` after ``to_int``), conversions (``{!r}``) and ``{{``/``}}`` work as in TTP. A named field (``{x}``) keeps the value unchanged, as TTP's ``KeyError`` does; any other exception Python raises (``{:d}`` on text, ``{1}``) fails the parse, and so does a ``string`` that isn't a string (``AttributeError``). An ``ipaddress`` value (after ``to_ip``) takes Python's specs (``{:>20s}``, ``{:x}``, ``{:#_b}``). A method or internal attribute (``{0.upper}``, ``{0.__class__}``), whose repr Python writes, and ``{:c}`` of a surrogate code point fail the parse as unsupported
   * - ``resub`` ✅
     - ``resub(old, new, count=1)``: Python's ``re.sub``. It replaces the first match by default. The replacement uses Python's syntax (``\1``, ``\g<name>``; ``$`` is a plain character). ``old`` can name a template variable: its value is matched as plain text (``re.escape``), as in TTP. A replacement that names a group that can match empty inside a greedy repetition without a maximum whose body can match empty (``\1`` of ``(a|)+``; not of ``(a|){1,3}`` or ``(a|)+?``) fails: Python's capture is that of the repetition's last, empty, iteration, which gottp's regex engine doesn't run (`#337 <https://github.com/roc-ops/gottp/issues/337>`_)
   * - ``prepend`` ✅
     - Prepend provided string at the beginning of match result
   * - ``append`` ✅
     - Append provided string to the end of match result
   * - ``copy`` ✅
     - ``copy("name")`` adds the field ``name`` with a copy of the value at that point of the chain: ``{{ last | copy("ip") | split(".") | item(-1) }}`` keeps the whole address in ``ip``
   * - ``raise`` ✅
     - ``raise(message="")`` raises ``RuntimeError(message)``, which fails the parse, as in TTP
   * - ``default`` ✅
     - Default value for a record without the variable. A matched value is kept, also an empty one, as in TTP. A ``default()`` variable without a regex of its own matches a missing last column, which takes the default; several such variables at the end of a line fill from the right when fewer values are there (gottp extension, #64; see :doc:`../Differences from Python TTP`). A line with a ``default()`` variable that has a regex of its own tries TTP's regex first, which needs the separator before the variable, and gottp's, where it is optional, only for a line TTP's doesn't match (`#395 <https://github.com/roc-ops/gottp/issues/395>`_)
   * - ``unrange`` ✅
     - ``unrange(rangechar, joinchar)``: expand ranges, as TTP does: ``unrange("-", ",")`` on ``1-3,5`` gives ``"1,2,3,5"``. A value without ``rangechar`` is kept. An item before a ``rangechar`` that ``int()`` can't read raises ``ValueError`` (``abc-def``), as in TTP; an item after one keeps the value. The arguments are text: a template variable's name is not its value (`#327 <https://github.com/roc-ops/gottp/issues/327>`_)
   * - ``uptimeparse`` ✅
     - Parse uptime string and convert to seconds
   * - ``truncate`` ✅
     - ``truncate(n)``: keep the first ``n`` words of the value split on spaces, when it has that many (a negative ``n`` drops words from the end), as in TTP. ``truncate("1")`` raises ``TypeError``
   * - ``to_cidr`` ✅
     - ``to_cidr``: the sum of the 1 bits of each ``.``-separated part, as TTP computes it: ``"255.255.255.0"`` gives the integer ``24`` (and ``"3"`` gives ``2``). A value it can't read is kept
   * - ``replaceall`` ✅
     - ``replaceall(new, old1, old2, ...)``: replace each ``old`` with ``new``; with one argument it is replaced with ``""``. An ``old`` naming a list variable replaces each of its strings, and one naming a dict variable replaces each key's text (or list of texts) with the key, as in TTP; one naming a string variable replaces nothing, as in TTP (`#327 <https://github.com/roc-ops/gottp/issues/327>`_). ``new`` is text. A dict's replacements run in the order it is written, as in TTP (`#369 <https://github.com/roc-ops/gottp/issues/369>`_); for a dict passed to the parse, whose order gottp doesn't know, a result the order would change fails the parse
   * - ``resuball`` ✅
     - ``resuball(new, old1, old2, ...)``: replace every match of each regex with ``new``, as TTP does; with one argument it is a regex replaced with ``""``. An argument naming a template variable is, as in TTP: a string, matched as plain text; a list, of regexes (items that aren't strings are skipped); a dict, of replacements to a regex or a list of regexes. A dict's replacements run in the order it is written, as in TTP (`#336 <https://github.com/roc-ops/gottp/issues/336>`_); for a dict passed to the parse, whose order gottp doesn't know, the parse fails when the dict's replacements can interact and their order may change the result
   * - ``rlookup`` ✅
     - ``rlookup(name, add_field=False)``: the value of the first key of the table ``name`` that is in the match (a substring of it), which replaces the match, or with ``add_field`` is added as that field, as in TTP (`#328 <https://github.com/roc-ops/gottp/issues/328>`_). Keys are taken in the order the table is written, as in TTP: its top level, a dict inside it, an ``ini`` section or a ``csv`` row (`#370 <https://github.com/roc-ops/gottp/issues/370>`_). For a ``ParseOptions.Lookups`` table, whose order gottp doesn't know, the parse fails when more than one key matches with different values, rather than guess
   * - ``to_net`` ✅
     - ``to_net``: ``ipaddress.ip_network`` of the value (``IPv4Network``/``IPv6Network`` with ``"ipv4"``/``"ipv6"``), an ``ipaddress`` object whose attributes the functions after it read (``broadcast_address``, ``num_addresses``, ``supernet``, ...). A network with host bits set (``10.0.0.1/8``) or text that isn't a network raises ``ValueError``, as in TTP (`#324 <https://github.com/roc-ops/gottp/issues/324>`_)
   * - ``print`` ✅
     - Print match result to terminal (for debugging)
   * - ``ip_info`` ✅
     - Replace an IP address or interface (text ``to_ip`` reads, or an ``ipaddress`` object) with the dict of its attributes TTP's ``ip_info`` gives (``version``, ``network``, ``netmask``, ``hosts``, ...). Text ``to_ip`` can't read, and a network, are kept
   * - ``dns``, ``rdns`` ✅
     - DNS forward and reverse lookups; they need network access
   * - ``geoip_lookup``
     - Not supported: TTP looks the address up in a MaxMind GeoIP2 database, which gottp doesn't port (`#698 <https://github.com/roc-ops/gottp/issues/698>`_). The compile warns, and a parse that runs it fails with an error naming ``geoip_lookup`` and #698, rather than give a value. A custom match function of the name replaces it
   * - ``gpvlookup`` ✅
     - ``gpvlookup(name, add_field=False, record=False, multimatch=False)``: the table ``name`` maps keys to lists of glob patterns (``fnmatch``); the match becomes the list of the first key with a pattern that matches it or, with ``multimatch=True``, of every matching key; ``add_field`` adds the list as that field instead, and ``record`` saves it in that template variable, as in TTP (`#328 <https://github.com/roc-ops/gottp/issues/328>`_). Keys are taken in the table's written order, as for ``rlookup``
   * - ``to_unicode`` ✅
     - No-op: Go strings are already Unicode
   * - ``macro`` ✅
     - Run match result against macro function
   * - ``chain`` ✅
     - Add the functions a template variable holds, when the template compiles, as TTP's ``extract_chain`` does when it builds the template: the variable can be in ``<vars>`` or, with the Python-style API, given as ``ParserOptions.Vars`` or with ``AddVars`` before ``AddTemplate`` (TTP's ``vars=`` and ``add_vars`` before ``add_template``, `#357 <https://github.com/roc-ops/gottp/issues/357>`_). A ``chain()`` naming no such variable is dropped, with a compile warning, as in TTP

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
     - ``cidr_match(prefix)``: keep the match when its network overlaps ``prefix`` (``to_net`` of it; a template variable's value when it names one), an address being a ``/32`` or ``/128`` network, as TTP's ``ipaddress`` check does, for IPv4 and IPv6 (`#325 <https://github.com/roc-ops/gottp/issues/325>`_): ``10.0.0.1/8`` overlaps ``10.1.0.0/16``. Text that isn't an IP address is kept, as is a value that is no ``ipaddress`` object (an int). A ``prefix`` that isn't a network (``"abc"``, ``"10.0.0.1/8"``) raises ``ValueError``, as in TTP
   * - ``column``
     - **gottp extension** (`#836 <https://github.com/roc-ops/gottp/issues/836>`_, ADR 0007): ``column("HDR")`` keeps the match only when the value sits under header cell ``HDR`` of its header line; otherwise the template line doesn't match that input line, as when ``contains`` fails, so a sibling template line may read it, and if none does it is an unmatched line. The header line is the nearest line above the value's line, within the lines its group reads (the whole input for a top-level group, the parent record's lines for a nested group), that holds every header the ``column()`` calls of some template line of the group name, each as a whole word (case-sensitive, with the line's start or end or a space on each side). ``HDR`` may hold single spaces: ``column("Age (sec)")``. The header line's cells are the spans of those headers and of its other words. The value passes when it overlaps its header's cell by at least one character and no other cell at all, so a left-aligned value starts under its header, a right-aligned one ends under it, and a wider one passes while it stays in the gaps beside its header; a value that touches another cell fails, even by less than its own (ADR 0007, amended 2026-12-12). Positions count characters, not bytes, after expanding tabs to 8-column stops; a wide (East Asian) character counts as one. An empty capture, or none, passes. The match fails when there is no header line in scope, when a header occurs twice in it (ambiguous), when the value's line is itself a header line of any of the group's column lines, when the value spans lines, on a line whose regex TTP cuts at ``_start_`` or ``_end_`` before any capture (each variable then gets the whole match text, which has no column), and when the argument isn't one quoted header text (not empty, no tab or line break, no space at either end, no two spaces in a row). A header can't contain ``|``: ``column("A|B")`` is split at the ``|``, as Python TTP splits every function chain at a ``|``, quoted or not, so ``column()`` is dropped and no column check runs for that variable; the compile warns that ``column()`` was dropped because its header contains ``|`` (or, when a piece of the split can't be read, fails naming that limit). Unlike ``re()``, ``column()`` takes no ``<vars>`` name, so there is no workaround. The warning lists the pieces, since a piece that is a function name (``column("A|upper|B")``) runs on its own. Generate never writes such a header (`#844 <https://github.com/roc-ops/gottp/issues/844>`_). The header must be a quoted string: a bare word is read as its own text, not as a ``<vars>`` name (``column(H)`` checks a header named ``H``), and any other argument, or a quoted header that isn't a valid header text (empty, a space at either end, a tab or line break, two spaces in a row), fails the check on every row, so the compile warns for each, saying why; ``column(("Status"))`` is the header ``Status`` and gives no warning (`#863 <https://github.com/roc-ops/gottp/issues/863>`_). The header line is per group: a later table whose header line holds every header of some column line of the group replaces the earlier header for all of them, and a row whose own headers that line lacks fails. Known limits: a later table's header replaces the earlier one only when it holds every header name of at least one column line's set; a header with some but not all of a set (``Name`` but not ``Status``), or none of the group's checked names (no line's full header set), doesn't, so its header line and rows are read against the earlier one, as without ``column``; a data row that holds, as whole words, every header name of any column line of the group, a sibling line's set included (a description word ``Speed`` when another line checks ``column("Speed")``), becomes the header line for the whole group, so that row and the rows below it fail (unmatched lines) until the next real header line, unless their values happen to sit under its words; Generate (`#838 <https://github.com/roc-ops/gottp/issues/838>`_) never pins a header whose name shows up as a whole word in a data row of its samples, and leaves that table's rows in doubt (gate 1 fails). Multi-line headers aren't read. Python TTP has no ``column``: it logs an error and keeps the value, so a template that uses it runs as meant in gottp only. ``gottp export ttp`` (or ``parser.ExportTTP``, or the editor's **Export Python TTP template…**) writes the copy Python TTP runs: it strips every ``column()`` call, one a custom function replaces too (the export can't see the compile or parse options), and nothing else but ``yang=``, with a warning for each (`#837 <https://github.com/roc-ops/gottp/issues/837>`_; see docs/PARSER_LIBRARY.md, *The Python TTP export*). Where several start lines (``_start_``) match the first record's line, gottp, as TTP, takes the last one, and a ``column()`` that fails there drops the record: put the start line whose column check passes on the first record last. A function named ``column`` in ``CompileOptions`` or ``ParseOptions`` replaces the check. A variable *named* ``column`` (``{{ column }}``) is a plain variable

Python type methods
-------------------

When a match variable function isn't a match function (and isn't a custom function from ``CompileOptions`` or ``ParseOptions``), Python TTP 0.10.1 calls the value's own method or attribute of that name (``getattr(data, name)``, ``ttp.py:2464``). gottp does the same, with Go ports of **Python 3.12's** methods of the value's type:

* A **True or False result is a filter**: ``{{ name | isalpha }}`` drops the match when the value isn't all letters. Any other result **replaces the value**: ``{{ v | find("2") }}`` saves an int, ``{{ v | partition(",") }}`` a list (a tuple is a list).
* The arguments are the call's Python values, as TTP passes them (a template variable's name isn't replaced by its value here).
* A name the value's type doesn't have (``{{ v | to_int | upper }}``) is Python's ``AttributeError``, which TTP logs and skips: the **value is kept**.
* **Any other exception fails the parse**, as it fails Python TTP's: ``index("z")`` when there is no ``z`` (``ValueError``), ``center("a")`` (``TypeError``), ``"{}-{}" | format("x")`` (``IndexError``). ``Parse`` returns an error naming the variable, the call and the exception. Only a line Python TTP runs the method on counts: TTP runs a group's other lines only from its first start line on, and not at all if no line matches the start line, its lines other than ``_end_`` lines only up to the last ``_end_`` line, and a child group's lines only inside its parent's match. A raise on any other line fails neither engine's parse.
* Methods follow **Python 3.12**, Unicode 15.0.0 included: ``upper("straße")`` is ``STRASSE``, ``title`` capitalizes after any uncased character (``they're`` is ``They'Re``), a final ``Σ`` lowercases to ``ς``, the ``is*`` tests and the whitespace that ``split()`` and ``strip()`` remove are Python's character classes.
* A name that is a TTP match function wins, as in TTP: ``count``, ``copy``, ``join``, ``isdigit`` and ``append`` are TTP's functions, not the methods.

The value's type is its Go form: ``str`` is a string, ``int`` is an int (``to_int``), ``float`` a float64 (``to_float``), ``list`` a list (``split``), ``dict`` a map (``ip_info``), ``bool`` a bool, which has int's methods, as in Python, and an ``ipaddress`` object (``to_ip``, ``to_net``) has its class's attributes (see `ipaddress objects`_).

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
   * - ``ipaddress`` objects
     - attributes ``broadcast_address``, ``compressed``, ``exploded``, ``hostmask``, ``ip``, ``ipv4_mapped``, ``is_global``, ``is_link_local``, ``is_loopback``, ``is_multicast``, ``is_private``, ``is_reserved``, ``is_site_local``, ``is_unspecified``, ``max_prefixlen``, ``netmask``, ``network``, ``network_address``, ``num_addresses``, ``prefixlen``, ``reverse_pointer``, ``scope_id``, ``sixtofour``, ``teredo``, ``version``, ``with_hostmask``, ``with_netmask``, ``with_prefixlen``; method ``supernet``

ipaddress objects
~~~~~~~~~~~~~~~~~

``to_ip`` and ``to_net`` return Python's ``ipaddress`` objects (``IPv4Address``, ``IPv4Interface``, ``IPv4Network`` and the IPv6 ones), ported from Python 3.12.3, as TTP does (`#324 <https://github.com/roc-ops/gottp/issues/324>`_). The functions after them read the object as TTP's do:

* Its attributes, each of its class's, as Python computes them: ``{{ ip | PHRASE | to_ip | network | to_str }}``, ``{{ ip | to_ip | version }}``, ``{{ net | to_net | num_addresses }}``. A ``True`` or ``False`` attribute is a filter, as in TTP: ``{{ ip | to_ip | is_private }}`` keeps private addresses only. ``supernet`` takes ``prefixlen_diff`` and ``new_prefix``. An attribute the object's class lacks (``to_ip | broadcast_address`` on an address) keeps the value, as TTP's ``AttributeError`` does.
* ``to_str``, ``sformat``, ``to_int`` (an address's integer), ``ip_info`` and ``cidr_match`` take the object as TTP's do; ``append``, ``prepend`` and ``join`` keep it.
* A function written for text raises as in TTP: ``to_ip | contains("10")`` (``TypeError: argument of type 'IPv4Address' is not iterable``), ``to_ip | isdigit`` (``AttributeError``).
* **gottp extensions**, where TTP's reading would drop data gottp's text value kept before v0.3: ``is_ip``, ``equal`` and ``notequal`` read the object as its text (TTP's never match it), and so do ``lookup``, ``rlookup``, ``gpvlookup``, ``record``, ``macro`` and the DNS functions (TTP passes the object: a lookup finds no key, a macro gets the object).
* Once the variable's functions are done, the value is kept as its text, in a list or a dict too (``to_ip | to_list``, ``to_ip | copy("c")``), the text TTP's JSON and YAML outputs print. A group function or macro, and the results, see the text.
* ``packed`` (bytes) and the network methods that return iterators or take another object (``hosts``, ``subnets``, ``address_exclude``, ``overlaps``, ``subnet_of``, ``supernet_of``, ``compare_networks``) are not ported: they fail the parse, saying so.

``upper``, ``lower``, ``strip``, ``lstrip``, ``rstrip``, ``split``, ``replace``, ``startswith`` and ``endswith`` are not TTP match functions, so they are these methods. gottp used to have its own versions, which differed from Python: ``split`` trimmed each part and split on ``,`` by default (Python splits on whitespace), ``replace`` ignored its count, ``startswith``/``endswith`` took no tuple or start/end, ``strip`` treated ``None`` as the characters ``N``, ``o``, ``n``, ``e``, ``upper``/``lower`` used Go's simple case mappings (``ß`` stayed ``ß``) and all of them turned a number into a string first, where Python keeps the value.

Not ported, with a compile warning (``GetWarnings()``), and the value is kept:

* Methods that change the value in place: list ``clear``, ``extend``, ``insert``, ``pop``, ``remove``, ``reverse``, ``sort``; dict ``clear``, ``pop``, ``popitem``, ``setdefault``, ``update``. They return ``None``, which Python TTP saves as the value; gottp keeps the value instead.
* Methods whose result has no JSON form: ``str.encode`` and ``int.to_bytes`` (bytes), and the class methods ``int.from_bytes``, ``float.fromhex`` and ``dict.fromkeys``.

Differences from Python TTP (see also ``test/comparison/KNOWN_DIFFERENCES.md``):

* ``keys``, ``values`` and ``items`` give lists (``items`` as ``[key, value]`` lists) with the keys sorted, where Python TTP's dict has them in insertion order (`#414 <https://github.com/roc-ops/gottp/issues/414>`_). Python TTP saves the view object itself, which its JSON and YAML outputs can't write.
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

