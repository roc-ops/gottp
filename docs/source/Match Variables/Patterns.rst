Patterns
========

A match variable without a pattern matches one word (``WORD``). A built-in
pattern or ``re()`` sets the regex the variable matches.

Built-in Patterns
-----------------

These are TTP's patterns, with the same regexes:

.. list-table::
   :widths: 15 40 45
   :header-rows: 1

   * - Pattern
     - Regex
     - Matches
   * - ``WORD``
     - ``\S+``
     - One run of non-whitespace (the default)
   * - ``PHRASE``
     - ``(\S+ {1})+?\S+``
     - Two or more words separated by single spaces
   * - ``ORPHRASE``
     - ``\S+|(\S+ {1})+?\S+``
     - One word, or words separated by single spaces
   * - ``ROW``
     - ``(\S+ +)+?\S+``
     - Two or more words separated by one or more spaces
   * - ``DIGIT``
     - ``\d+``
     - Digits
   * - ``IP``
     - ``(?:[0-9]{1,3}\.){3}[0-9]{1,3}``
     - An IPv4 address only
   * - ``PREFIX``
     - ``IP`` + ``/[0-9]{1,2}``
     - An IPv4 prefix (``10.0.0.0/8``)
   * - ``IPV6``
     - ``(?:[a-fA-F0-9]{1,4}:|:){1,7}(?:[a-fA-F0-9]{1,4}|:?)``
     - An IPv6 address
   * - ``PREFIXV6``
     - ``IPV6`` + ``/[0-9]{1,3}``
     - An IPv6 prefix
   * - ``MAC``
     - ``(?:[0-9a-fA-F]{2}(:|\.|\-)){5}([0-9a-fA-F]{2})|(?:[0-9a-fA-F]{4}(:|\.|\-)){2}([0-9a-fA-F]{4})``
     - A MAC address as ``aa:bb:cc:dd:ee:ff``, ``aabb.ccdd.eeff`` or with ``-``. gottp writes the groups as non-capturing ``(?:...)``; it matches the same text
   * - ``_line_``
     - ``.+``
     - Any line; see :doc:`Indicators`

``\d``, ``\s`` and ``\w`` are Unicode, as in Python. So ``WORD`` stops at a
no-break space, and ``DIGIT`` matches Arabic-Indic digits.

Usage
-----

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface | WORD }}
    ip address {{ ip | IP }} {{ mask }}
    description {{ description | ORPHRASE }}
   </group>

Regular expressions
-------------------

``re()`` gives the variable a regex of its own:

.. code-block:: xml

   <group name="data">
   value: {{ value | re("\\d+") }}
   </group>

The argument is a Python string, so ``re("\\d+")`` and ``re(r"\d+")`` are both
the regex ``\d+``. ``re()`` can also name a template variable that holds the
regex (``re("my_regex")``), which is the way to use a regex with ``|`` in it.

Regexes are read as Python 3.12's ``re`` reads them and run on Go's RE2 engine.
Python syntax RE2 lacks, such as ``\Z`` and ``(?x)``, is translated, and ``(?i)``
matches what Python's does (``i`` also matches ``ı`` and ``İ``; under ``(?a)`` only
ASCII letters fold). Where RE2 would match differently from Python, gottp runs the
regex on its own engine: a ``\b`` or ``\B`` next to a non-ASCII letter or digit
(``\b`` is Unicode, as in Python), a ``$`` before a final newline, and the empty
matches of ``resub`` and ``resuball``. Backreferences (``\1``, ``(?P=name)``),
lookahead and lookbehind, conditional and atomic groups and possessive
quantifiers can't be expressed in RE2, so they fail the compile. A
``\N{name}`` escape matches the character Unicode names, in any case
(``\N{em dash}``); a Unicode name alias or a Hangul syllable name, which
Python also knows, fails the compile.
See :doc:`../Differences from Python TTP`.

How a template line matches
---------------------------

Each template line becomes one regex that must match a whole data line. Since
v0.1.14 these rules are TTP's:

* **Spaces between words**: a run of spaces or tabs between text and variables
  matches any run of spaces or tabs. ``a  {{ x }}`` matches ``a 1``, ``a\t1``
  and ``a     1``.
* **Indent**: a template line's leading whitespace must match exactly. A line
  indented with two spaces matches data indented with exactly two spaces, and a
  tab matches only a tab (`#30 <https://github.com/roc-ops/gottp/issues/30>`_).
  A template with no tags keeps its first line's indent too.
* **Trailing whitespace**: the data line may have trailing spaces or tabs, and
  a greedy capture keeps them: ``name {{ x | re(".*") }}`` on ``name foo bar  ``
  gives ``"foo bar  "`` (`#33 <https://github.com/roc-ops/gottp/issues/33>`_).
  Add ``| rstrip`` to drop them. ``WORD``, ``PHRASE`` and ``ORPHRASE`` don't
  capture them.
* **Blank lines**: an empty data line, or one of only spaces and tabs, is
  matched like any other line, so ``re(".*")`` and ``_line_`` can match it
  (`#162 <https://github.com/roc-ops/gottp/issues/162>`_).
* **Line endings**: gottp trims a trailing ``\r`` from each data line, so CRLF
  input gives the same values as LF input. Python TTP keeps the ``\r`` in a
  capture that can match it.
* **One template line per data line**: when several template lines of a group
  match a data line, one of them is used, in TTP's order (start lines first).
