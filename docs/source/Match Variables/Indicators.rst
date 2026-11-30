Indicators
==========

Indicators are special variable names, or functions, that change how a
template line matches. They work as in Python TTP.

_start_
-------

``{{ name | _start_ }}`` or ``{{ _start_ }}``

Marks a start line: a data line it matches starts a new record. A group's
first line is always a start line. With ``_start_``, other lines can start
records too. Lines that aren't start lines only add to the current record.

.. code-block:: xml

   <group name="config">
   interface {{ interface | _start_ }}
    ip address {{ ip }}
    description {{ description }}
   !{{ _end_ }}
   </group>

On this data, both TTP and gottp give two records and drop
`` description late``, which comes after the first ``!``. Without the
``!{{ _end_ }}`` line, both add ``description: late`` to the ``Gi1`` record.

.. code-block:: text

   interface Gi1
    ip address 1.1.1.1
   !
    description late
   interface Gi2
    ip address 2.2.2.2
   !

.. code-block:: json

   {"config": [{"interface": "Gi1", "ip": "1.1.1.1"},
               {"interface": "Gi2", "ip": "2.2.2.2"}]}

A ``{{ _start_ }}`` or ``{{ _end_ }}`` line with no other text matches only a
blank line (with at least the line's indent), in TTP and gottp alike. Put the
indicator on a line with text, as above.

_end_
-----

``{{ name | _end_ }}`` or ``text {{ _end_ }}``

Ends the current record. Data lines after it are ignored until a start line
matches again. Values on an ``_end_`` line are discarded.

The line ends at a {{ _start_ }} or {{ _end_ }} variable
--------------------------------------------------------

As in Python TTP, a line's regex stops at a variable named ``_start_`` or
``_end_``: the text and variables after it are dropped, and so is the
whitespace just before it.

* ``interface {{ _start_ }}`` matches ``interface`` (with trailing spaces or
  not), but not ``interface Gi1``.
* ``interface {{ name }} {{ _start_ }}`` matches ``interface Gi1`` but not
  ``interface Gi1 extra``.
* ``exit {{ _end_ }} now`` matches ``exit``, not ``exit now``.
* In ``interface {{ _start_ }} {{ name }}``, ``name`` isn't captured from the
  data and gets no value. On an ``_end_`` line with no capture left, such as
  ``exit {{ _end_ }} {{ w }}``, every variable of the line, ``_end_`` too, gets
  the whole matched line with a newline first (``"\n exit"`` for `` exit``), as
  in Python TTP, and the line no longer ends the group. ``GetWarnings()`` names
  such a variable when the template compiles. Put the indicator last, or use it
  as a function: ``interface {{ name | _start_ }}``.
* With ``_exact_space_`` the space before the indicator is kept:
  ``interface {{ _start_ | _exact_space_ }}`` matches ``interface `` but not
  ``interface``.
* ``_start_`` or ``_end_`` used as a function (``{{ name | _start_ }}``)
  doesn't cut the line.
* **gottp extension:** ``{{ _start_ | re("...") }}`` (or ``_end_``) is not cut:
  it matches its regex, so ``interface {{ _start_ | re("Gi\\S+") }}`` matches
  ``interface Gi1`` only. Python TTP ignores the ``re()`` and cuts the line
  there.

_line_
------

``{{ name | _line_ }}``

Matches any line (``.+``). It is the lowest-priority line in its group: it is
used only when no other template line matches the data line. Use it with
``joinmatches`` to collect lines:

.. code-block:: xml

   <group name="logs">
   log {{ name }}
    {{ lines | _line_ | joinmatches }}
   </group>

On ``log a`` / `` line one`` / `` line two`` this gives
``{"logs": {"lines": "line one\nline two", "name": "a"}}`` in both TTP and
gottp.

_headers_
---------

``Header1   Header2   Header3 {{ _headers_ }}``

New in v0.1.14 (`#68 <https://github.com/roc-ops/gottp/issues/68>`_). Parses
a fixed-width table. The text before ``{{ _headers_ }}`` is the header row.
Each header becomes a variable that captures its column by position; the
column widths come from the header row, as in TTP.

.. code-block:: xml

   <group name="ports">
   Port      Status    Vlan {{ _headers_ }}
   </group>

.. code-block:: text

   Port      Status    Vlan
   Gi1       up        10
   Gi2       down      20

Result (TTP and gottp):

.. code-block:: json

   {"ports": [{"Port": "Gi1", "Status": "up", "Vlan": "10"},
              {"Port": "Gi2", "Status": "down", "Vlan": "20"}]}

TTP's quirks are kept: the header row itself is dropped, and so is any row that
has a header's name inside that header's column. A row of only spaces matches
with empty values. The last column takes the rest of the line. ``columns(N)``
sets how many columns must be present.

gottp accepts one or two headers, headers that aren't Python identifiers
(``Port-Id``) and headers named ``None``, ``True`` or ``False``, where TTP
raises. It rejects at compile time another variable on the ``_headers_`` line,
duplicate header names, and headers named after an indicator or ``ignore``.

_exact_
-------

``{{ name | _exact_ }}``

TTP turns digits in a line's text into ``\d+``, so ``ipv4 unicast {{ n }}``
also matches ``ipv6 unicast a``. ``_exact_`` keeps the digits as written:
``ipv4 unicast {{ n | _exact_ }}`` matches only ``ipv4 unicast ...``.

_exact_space_
-------------

``{{ name | _exact_space_ }}``

Keeps the line's spaces as written instead of matching any run of spaces or
tabs. Trailing whitespace on the data line is still allowed, as in TTP.

Written as a variable of its own, ``{{ _exact_ }}`` or ``{{ _exact_space_ }}``
is an indicator in gottp: it keeps the line exact, captures nothing and needs
no space before it, so ``mtu {{ x }} {{ _exact_ }}`` matches ``mtu 1500``. This
is a gottp extension. In TTP only the text ``_exact_`` or ``_exact_space_`` on
the line matters, and the variable is a ``WORD`` variable of that name, so the
line needs another word and the results get it. gottp warns once per template that such a
line isn't portable to TTP. The function form behaves the same in both.

ignore
------

``{{ ignore }}`` or ``{{ ignore("regex") }}``

Matches text without saving it. Without an argument it matches one word
(``WORD``). The argument is a regex given as a Python string
(``ignore("\\S+")`` is ``\S+``), or the name of a template variable that holds
the regex, which is the way to use a regex with ``|`` in it.

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
    {{ ignore }} address {{ ip }}
   </group>

This matches both `` ip address 1.1.1.1`` and `` ipv6 address ::1``.

Write ``ignore`` as the variable name. ``{{ comment | ignore }}`` doesn't
ignore anything: a line it matches fails the parse with ``KeyError: 'comment'``,
as in Python TTP (`#243 <https://github.com/roc-ops/gottp/issues/243>`_).
