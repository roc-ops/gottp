Differences from Python TTP
============================

This document outlines the key differences between GoTTP and Python TTP, including implemented features, enhancements, and limitations.

Architecture Differences
------------------------

**Stateless Compiled Templates**

GoTTP uses a stateless compiled template approach, unlike Python TTP which maintains state between parses:

* **Python TTP**: Stateful parser object, requires reset between parses
* **GoTTP**: Stateless compiled templates, can be used repeatedly without reset

**Example:**

Python TTP::

    parser = ttp(data="...", template="...")
    parser.parse()
    result = parser.result()
    parser.reset()  # Required before next parse

GoTTP::

    compiled, _ := gottp.CompileTemplate(template)
    result1, _ := compiled.Parse(inputs1, vars, options)
    result2, _ := compiled.Parse(inputs2, vars, options)  # No reset needed

**Thread Safety**

* **Python TTP**: Not thread-safe, requires separate parser instances
* **GoTTP**: Compiled templates are immutable and thread-safe, can be used concurrently

**Template Serialization**

* **Python TTP**: Templates are parsed on each run
* **GoTTP**: Templates can be compiled once and saved/loaded for faster startup

Feature Parity
--------------

✅ **Fully Implemented**

* Template parsing (XML-based)
* Pattern engine (regex generation)
* Match variables and indicators
* Basic and advanced match functions (most)
* Condition functions (all 14)
* Group functions (core set)
* Input system (text, YAML, JSON, CSV, file, directory)
* Output system (JSON, YAML, raw, CSV, table)
* Returners (terminal, file, syslog)
* Lookup tables
* Template variables
* Template tags
* Extend tags
* Doc tags
* Starlark macros (default, with performance optimizations)
* JavaScript macros (using goja)
* Python macros (optional, requires build tag)
* Native Go macros (for maximum performance, programmatic registration)
* Nested groups
* Result path formation
* Dynamic paths

✅ **All Major Features Implemented**

* All match functions (52/52)
* All group functions (21/21)
* All input loaders (8/8)
* All output formatters (10/10)
* CLI tool
* Database loaders (input and lookup)

❌ **Not Yet Implemented**

* Multiprocessing (Python-style; Go uses goroutines instead - not needed in Go)
* Lazy loader system (not needed in Go's compiled environment)
* Enhanced error messages with detailed context (planned)
* Template validation before parsing (planned)

Match Functions
---------------

**Implemented:** ✅

* String functions: upper, lower, strip, split, join, replace
* Type conversion: to, to_str, to_int, to_float, to_ip, to_list
* IP/MAC: IP, mac_eui
* Data manipulation: count, item, let, void, joinmatches, sformat, resub, prepend, append, copy, default, unrange, uptimeparse, truncate, to_cidr, replaceall, resuball, rlookup, to_net, print, macro, chain
* Condition functions: All 20 condition functions (contains, contains_re, startswith, endswith, equal, notequal, exclude, exclude_re, isdigit, notdigit, greaterthan, lessthan, is_ip, cidr_match, and their regex variants)
* Network functions: dns, rdns, ip_info, geoip_lookup, gpvlookup
* Unicode: to_unicode (no-op in Go, strings are UTF-8 by default)

**Not Implemented:** ❌

* All match functions are implemented

Group Functions
---------------

**Implemented:** ✅

* contains, set, record, delete, expand, itemize, lookup, containsall, exclude, excludeall, equal, to_int, contains_val, exclude_val, sformat, items2dict, to_ip
* Advanced: macro, functions/chain, cerberus, validate
* Note: void is handled via attribute instead of function

**Not Implemented:** ❌

* All group functions are implemented

Input Loaders
-------------

**Implemented:** ✅

* text, yaml, json, csv, file, directory, url, database

**Not Implemented:** ❌

* All input loaders are implemented

**Data lines**

Data lines keep their trailing spaces and tabs, as in Python TTP, but gottp trims a trailing ``\r`` from each line. With CRLF input, a Python TTP capture whose pattern can match ``\r`` (``{{ x | re(".*") }}``, ``{{ x | _line_ }}``) includes it at the end of a line; gottp's doesn't. ``PHRASE``, ``ORPHRASE`` and ``WORD`` captures behave the same in both.

Output Formatters
-----------------

**Implemented:** ✅

* raw, json, yaml, csv, table, pprint, tabulate, excel, jinja2, n2g

**Not Implemented:** ❌

* All major output formatters are implemented

Returners
---------

**Implemented:** ✅

* self (default), terminal, file, syslog

**Not Implemented:** ❌

* All returners are implemented

Macro Languages
---------------

**Starlark** ✅ (Default)

* Python-like syntax
* Safe and fast
* Fully supported
* Python macro blocks run as Starlark. gottp adds Python built-ins Starlark lacks and reads some Python-only syntax (generator expression arguments, unknown escapes, iterating a string); see :doc:`Macro Tag/Macro Tag` for what is covered and what still fails to compile

**JavaScript** ✅

* Using goja runtime
* Fully supported
* May have minor differences from Python TTP's JavaScript support

**Python** ✅ (Optional)

* Requires CGO and build tag: ``go build -tags python``
* Requires Python 3.x development headers
* Fully supported but may have minor differences

API Differences
---------------

**Go-Idiomatic API**

GoTTP provides a stateless, compiled template API:

.. code-block:: go

   compiled, err := gottp.CompileTemplate(template)
   result, err := compiled.Parse(inputs, vars, options)

**Python-Compatible API**

For easier migration, GoTTP also provides a stateful API similar to Python TTP:

.. code-block:: go

   parser := gottp.NewParser()
   parser.AddTemplate(template)
   parser.AddInput("Default_Input", data)
   parser.Parse()
   result := parser.Result()

Template Syntax
---------------

✅ **100% Compatible**

GoTTP templates use the exact same syntax as Python TTP. Templates written for Python TTP should work with GoTTP without modification.

Function calls are read as Python TTP reads them (see :doc:`Match Variables/Functions`, "Function call syntax"). The differences:

* Python TTP evaluates arguments with ``eval``; gottp reads Python literals and bare names only. An expression such as ``1 + 2`` or a name of a Python built-in (``str``, ``int``) isn't evaluated: the first is passed as its text ``"1+2"`` with a compile warning, the second is the text ``"str"``.
* An unquoted word Python TTP can't evaluate, such as ``set(auto-decision)`` (``auto - decision`` in Python, so TTP exits), is the text ``"auto-decision"`` in gottp, with a compile warning that suggests ``set("auto-decision")``.
* A tuple argument is a list, and a dict argument's keys are not kept in the order written.
* Where Python TTP stops with ``SystemExit`` or raises ``TypeError`` for a call it can't read (``macro(name='m')``, ``<output macro=""/>``), gottp returns a compile error.
* Python TTP logs an unknown function name (with its ``guess`` suggestions) when it meets it; gottp adds a ``GetWarnings()`` entry when the template compiles.

**default() without a regex (gottp extension, #64):** a match variable with ``default()`` and no regex of its own matches any text (``.*?``), where Python TTP gives it the ``WORD`` regex (``\S+``). So a trailing ``{{ col | default("") }}`` makes the last column optional, and it may hold text with spaces:

* ``{{ port }} {{ state }} {{ descr | default("") }}`` matches ``Gi2 down`` (``descr`` is ``""``) and ``Gi3 up core link`` (``descr`` is ``"core link"``). Python TTP drops both lines.
* The whitespace between the text and the variable is not captured: ``ip address {{ ip | default("none") }}`` on ``ip address 1.1.1.1/24`` gives ``"1.1.1.1/24"``. When the template puts the text right against the variable (``ip foo{{ x | default("a") }}``), the space in the data is captured (``ip foo bar`` gives ``" bar"``); Python TTP doesn't match that line.
* Two or more such variables that end the line, separated only by spaces or tabs, split their columns as TTP's ``WORD`` does when all are there (#166): ``{{ a | default("x") }} {{ b | default("y") }}`` on ``foo bar`` gives ``a`` ``"foo"``, ``b`` ``"bar"``. When fewer values are there, they fill the last columns and the defaults the others: ``foo`` gives ``a`` ``"x"``, ``b`` ``"foo"``, so ``{{ rate }} {{ scn | default("") }} {{ asfid | default("") }}`` on ``0     <blank column>     0`` gives ``scn`` ``""``, ``asfid`` ``"0"``. TTP drops such lines. The last one still takes any further text: ``foo bar baz`` gives ``b`` ``"bar baz"``. This holds when the variable before the run takes one word: after a ``PHRASE`` or ``ORPHRASE`` variable, which takes one word in gottp, ``D {{ desc | ORPHRASE }} {{ a | default("") }} {{ b | default("") }}`` on ``D foo bar 1 2`` gives ``desc: "foo", a: "bar", b: "1 2"``, where TTP gives ``desc: "foo bar", a: "1", b: "2"`` (#218). A run whose first variable is glued to text (``ID{{ a | default("A") }} {{ b | default("B") }}``) needs the first value right after the text: ``ID1 2`` matches, ``ID 1 2`` doesn't, as in TTP.
* Elsewhere on a line only the last such variable gets ``.*?``; the others get ``\S*``, which is TTP's ``WORD`` when the column is there and empty when it is missing. So one followed by literal text matches a single word, as in TTP: `` description {{ d | default("") }} vlan {{ v | default("") }}`` doesn't match `` description my desc vlan 5``.
* Only this ``.*?`` capture takes the default when it is empty. A value a regex of the template's own matched, empty or blank, is kept as it is, as in TTP (#165): ``{{ d | re(".*") | default("x") }}`` on a line ``" "`` gives ``""``. TTP applies a ``default()`` only to a record without the variable.
* A line made only of ``default()`` variables without their own regex doesn't match blank lines, as in TTP. One with an explicit ``re(".*?")`` does.
* Give the variable a regex (``{{ col | WORD | default("") }}``) to get TTP's behaviour.

**set() on a line with text (gottp extension, #154):** ``{{ var | set("value") }}`` on a template line with other text sets ``var`` whenever the line matches. Python TTP sets it only when the matched data line is exactly the line's text, so:

* A ``set()`` variable after a capturing variable or ``{{ ignore }}`` (``interface upstream {{ cn }} {{ lc | set("_physical_") }}``) is never set by TTP, as the other variable's value is part of the matched text. gottp sets it, and warns when the template compiles ("not portable to Python TTP"). Real templates rely on it, so the behaviour stays.
* ``mtu {{ mtu | set("jumbo") }}`` matches ``mtu 9000`` in gottp, which sets ``mtu``; TTP doesn't match that line.
* A capturing variable after a ``set()`` variable on a line with text (`` state {{ s | set("on") }} {{ rest }}``) is captured by gottp; TTP cuts the line's regex at the ``set()`` variable and leaves it out. gottp warns ("not portable to Python TTP", #213).
* An unconditional ``set()`` (a line of only ``set()`` variables, ``{{ admin | set("up") }}``) is a group default in both: it fills a record without the variable and matches no data line (#71).

**{{ _start_ | re(...) }} (gottp extension, #136):** a line's regex ends at a ``{{ _start_ }}`` or ``{{ _end_ }}`` variable, as in Python TTP, except when that variable has its own ``re()``. gottp then matches the ``re()`` in its place: ``interface {{ _start_ | re("Gi\\S+") }}`` matches ``interface Gi1`` and not ``interface Te1``. Python TTP ignores the ``re()``, so that line matches only ``interface``. Templates that use it rely on the regex; drop the ``re()`` to get TTP's behaviour.

**Regexes are Python's (#151):** every regex a template gives (``re()``, the built-in patterns such as ``DIGIT`` and ``WORD``, ``ignore()``, ``{{ _start_ | re() }}``, a ``<vars>`` regex named in ``re()``, and the arguments of ``contains_re``, ``exclude_re``, ``startswith_re``, ``endswith_re``, ``notstartswith_re``, ``notendswith_re``, ``resub`` and ``resuball``) is read with Python 3.12's ``re`` syntax and translated to Go's RE2:

* ``\d``, ``\s`` and ``\w`` (and ``\D``, ``\S``, ``\W``), inside and outside ``[...]``, match what Python matches in a str pattern: Unicode digits (``١٢٣``), whitespace (no-break space, ``\x1c``-``\x1f``, ``\x85``) and word characters (``café``). So ``WORD`` (``\S+``) stops at a no-break space and ``DIGIT`` matches Arabic-Indic digits, as in TTP. ``(?a)`` and ``(?a:...)`` make them ASCII. ASCII text matches as before, except that ``\s`` now also matches the ASCII controls ``\v`` and ``\x1c``-``\x1f``, as Python's does.
* Python syntax Go lacks is translated: ``\Z``, ``\uXXXX``, ``\UXXXXXXXX``, ``{,n}``, ``(?#comment)``, ``(?x)`` verbose mode, ``(?a)``/``(?u)``, and a ``[`` inside a class, which Python reads as a literal (``[[:alpha:]]`` is not a POSIX class).
* ``resub`` and ``resuball`` replacements use Python's syntax: ``\1``, ``\g<1>``, ``\g<name>`` and string escapes; ``$`` is a plain character.
* Constructs Go's RE2 can't express fail the compile with an error naming them: backreferences (``\1``, ``(?P=name)``), lookahead and lookbehind, conditional and atomic groups, possessive quantifiers and ``\N{...}``. Python TTP supports them.
* A regex Python rejects too, given to one of the functions above, gives a compile warning and fails the parse when the function runs, as TTP's parse fails with ``re.error``.
* **Kept from Go (gottp extension):** ``\p{...}``, ``\P{...}`` and ``\z``, and the flags ``(?i)``, ``(?m)`` and ``(?s)`` after the start of a regex, which apply to the end of the enclosing group. Python rejects them (an ``re()`` regex is never at the start of its line's regex in TTP, so ``re("(?i)up")`` fails there); use ``(?i:up)`` to write a regex both accept. Other Go-only syntax is no longer accepted, as in TTP: ``\x{41}``, ``\Q...\E`` and ``(?U)`` are errors, and ``[[:alpha:]]`` is a set of characters, not Go's POSIX class.
* **Known difference:** Go's ``\b`` and ``\B`` are ASCII, so a word boundary next to a non-ASCII letter or digit is not found as Python finds it (``\bété\b``, #215). ``resub`` and ``resuball`` skip an empty match right after a match, where Python keeps it (#216). In ``resub`` and ``resuball``, ``$`` (outside MULTILINE mode) matches only at the very end of the value, where Python's also matches just before a final ``\n``: ``resub("b$", "Y")`` on ``ab\n`` gives ``aY\n`` in TTP and leaves the value unchanged in gottp. The other functions find such a ``$`` as Python does. Only values ending in ``\n`` are affected; a line's regex never sees one.

**Blank data lines:** a data line that is empty or holds only spaces and tabs is matched like any other line, as in Python TTP, so ``{{ x | _line_ }}``, ``re(".*")`` and ``re("[ ]+")`` can match it (#162). gottp skips such a line only for a template line whose regex can't match it.

Performance
-----------

**Compilation**

* **Python TTP**: Templates parsed on each run (~255-264µs per operation)
* **GoTTP**: Templates compiled once, can be reused and serialized (~18-19µs per operation)
* **Speedup**: ~13-14x faster

**Parsing**

* **Python TTP**: Interpreted execution (~316-317µs per operation)
* **GoTTP**: Compiled execution, generally faster for repeated parsing (~16-17µs per operation)
* **Speedup**: ~18-19x faster

**Concurrency**

* **Python TTP**: Requires separate parser instances
* **GoTTP**: Single compiled template can be used concurrently

**Benchmark Results**

Comprehensive benchmarks show GoTTP is approximately **16x faster** than Python TTP on average. See :doc:`Performance` for detailed benchmark results and methodology.

Error Handling
--------------

**Python TTP**: Python exceptions

**GoTTP**: Go error returns (standard Go error handling)

.. code-block:: go

   compiled, err := gottp.CompileTemplate(template)
   if err != nil {
       // Handle error
   }

Migration Guide
---------------

For detailed migration instructions, see :doc:`../MIGRATION_GUIDE`.

Key Points:

1. Templates work without modification
2. API usage differs (stateless vs stateful)
3. Error handling uses Go's error return pattern
4. Some advanced features may not be available yet

Test Coverage
-------------

GoTTP includes a comprehensive comparison test suite that validates output matches Python TTP:

**Test Results:**
* ✅ 48 tests passing - Core functionality verified (100% pass rate)
* ⏭️ 11 tests skipped - Known differences or external dependencies
* ❌ 0 tests failing - All tests either pass or are skipped for known differences

**Coverage:**
* ✅ All 52 match functions (all passing)
* ✅ 20/21 group functions (1 skipped - Cerberus validation)
* ✅ 3/8 input loaders (5 skipped - external dependencies)
* ✅ 4/10 output formatters (6 skipped - external libraries)
* ✅ All template structure features (nested groups, dynamic paths, indicators, etc.)
* ✅ All lookup features
* ✅ Starlark macros and match function macros

**Recent Fixes:**
* Dynamic path variables correctly removed from match results
* Output formatter functions (traverse) processed before formatting
* Start/end/line indicators correctly recognized
* Nested groups correctly processed
* CSV and PPrint formatters match Python TTP string representation
* `set` group function argument order corrected (source, target)
* `method="table"` now correctly saves each pattern match separately
* `resub` match function now correctly replaces only first occurrence by default

See ``test/comparison/README.md`` for details on running the comparison tests.

Future Work
-----------

Planned enhancements:

* Enhanced error messages with detailed context (line numbers, template locations) - ✅ Implemented
* Template validation before parsing (syntax checking, function name validation) - ✅ Implemented
* Performance optimizations - Ongoing
* Additional edge case handling - Ongoing
* Resolve table formatter nested list structure differences

