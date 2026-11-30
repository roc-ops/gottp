Returners
=========

The purpose of a returner is to return, emit or save data to a destination. The ``returner`` attribute is a comma-separated list, run in order: ``returner="file, self"`` writes the output's value to a file and returns it too. As in TTP, an output whose list has no ``self`` returns its data unchanged, as it was before the output's functions and formatter. ``returner=""`` is such a list, naming no returner, as in TTP; an output without ``returner`` returns its value (``self``).

.. warning::

   ``file`` and ``syslog`` have side effects, as in TTP: parsing a template whose output names them writes a file or sends UDP messages, from ``Parse`` and from every other parse call of the Go library. Check templates from elsewhere before you parse with them, or compile them with the Go library's ``CompileOptions{Sandbox: true}``, which fails the compile of a template with ``terminal``, ``file`` or ``syslog`` (or any other side effect: file reads, ``format="excel"`` with ``update``, the ``print``, ``dns`` and ``rdns`` match functions, the ``test`` input function and Python macros). A returner that fails (a ``url`` whose parent folder doesn't exist, a syslog server that doesn't resolve) fails the parse, as TTP's exceptions do.

   In the browser editor (the js/wasm build), which has no filesystem or network, ``file`` and ``syslog`` do nothing and the compiler warns.

.. list-table:: Returners
   :widths: 10 90
   :header-rows: 1

   * - Returner
     - Description
   * - ``self`` ✅
     - Return result to calling function (default)
   * - ``terminal`` ✅
     - Print results to terminal screen
   * - ``file`` ✅
     - Save results to a file
   * - ``syslog`` ✅
     - Send results over UDP to syslog servers

self
----

Default returner, data processed by output returned back to GoTTP for further processing, that way outputs can be chained to produce required results. Another use case is when GoTTP used as a module, results can be formatted and retrieved.

**Example:**

.. code-block:: xml

   <output format="json" returner="self"/>

terminal
--------

Results will be printed to terminal screen (stdout). Text (a formatter's output) is printed as it is. Anything else (no ``format``, or ``format="raw"``) prints as Python's ``str()`` of it, as TTP's ``print(str(data).replace("\\n", "\n"))`` does: a string inside a list or dict is quoted and escaped as Python's ``repr()`` writes it (``'it\'s'``, ``"a'b"``), and a dict's keys come in TTP's insertion order (#414; sorted for a dict whose order gottp doesn't know).

**Example:**

.. code-block:: xml

   <output format="json" returner="terminal"/>

file
----

Writes the output's value to a file, as TTP's file returner does. The value is what the output's formatter gave: its text as it is, or, for ``format="raw"`` or no format, Python's ``str()`` of the results (dict keys in TTP's insertion order, #414; strings quoted as Python's ``repr`` quotes them). An ``excel`` workbook is saved as an ``.xlsx`` file. Text is written as UTF-8 and replaces an existing file.

**Attributes:**

* ``url`` - the folder to write in, default ``./Output/``, relative to the working directory. It is created when it doesn't exist, but not its parents: ``url="a/b/"`` without ``a`` fails the parse, as TTP's ``os.mkdir`` does.
* ``filename`` - the file's name. Its ``strftime`` directives (``%Y``, ``%m``, ``%d``, ``%H``, ``%M``, ``%S`` and the others of macOS's ``strftime(3)``, which Python's ``time.strftime`` calls there, with the ``-``, ``_`` and ``0`` padding flags and the ``E`` and ``O`` modifiers) are filled when the output runs, in the C locale. Python's ``time.strftime`` calls the platform's ``strftime``, so gottp writes what it writes on macOS everywhere: a directive it doesn't know, such as ``%Q``, is written as ``Q`` (glibc, on Linux, writes ``%Q``). Then its ``{name}`` fields are filled from the template's variables, as Python's ``str.format``: the ``<vars>``, the variables passed to ``Parse``, getters such as ``gethostname`` and variables ``record`` saved, for the last input parsed. When a field names no variable, the filename is kept as written. An absolute filename ignores ``url``.

Without ``filename`` (or with ``filename=""``) the file is ``<output name>_output_<%Y-%m-%d_%H-%M-%S>.txt``, so the output needs a ``name``: without one the parse fails, as TTP raises ``TypeError``.

**Example:**

.. code-block:: xml

   <vars>hostname = "gethostname"</vars>
   <output format="json" returner="file" url="./Output/" filename="{hostname}_%Y-%m-%d.json"/>

syslog
------

Sends the output's value to syslog servers over UDP, as TTP's syslog returner (Python's ``logging.handlers.SysLogHandler``) does. The value is taken as a list of items; each item that isn't empty is traversed along ``path`` and sent, unless what that gives is empty. With ``iterate`` a list at ``path`` sends each of its items. Each message is ``<priority>`` followed by the item as Python's ``json.dumps`` writes it (dict keys in TTP's insertion order, #414), with no timestamp or hostname, so the default priority gives ``<622>{"interface": "Gi1", ...}``.

**Attributes:**

* ``servers`` - a server's address, or, in the tag's body, a list of them (``servers = ["10.0.0.1", "10.0.0.2"]``). Every item is sent to each server in turn. A comma doesn't separate servers: as in TTP, ``servers="a,b"`` is one name, which doesn't resolve and fails the parse. Without ``servers`` nothing is sent.
* ``port`` - UDP port, default ``514``.
* ``facility`` - a number, or a facility name such as ``local7``, default ``77``. The priority is ``facility * 8 + 6`` (severity info). Any other text sends nothing, as each message fails in TTP.
* ``path`` - dotted path to the items in each result, default none. An item the path doesn't fit is skipped.
* ``iterate`` - send each item of a list at ``path``, default true. Any attribute text is true, as in TTP, so turn it off in the tag's body: ``iterate = False``.
* ``interval`` - milliseconds to wait before each message, default ``1``. Set it in the tag's body (``interval = 10``): as in TTP, ``interval="10"`` as an attribute fails the parse.

**Example:**

.. code-block:: xml

   <output returner="syslog" path="interfaces" port="514">
   servers = ["192.168.1.175", "192.168.1.176"]
   interval = 10
   </output>
