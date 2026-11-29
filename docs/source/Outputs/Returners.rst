Returners
=========

The purpose of a returner is to return, emit or save data to a destination. GoTTP's ``self`` and ``terminal`` returners work. ``file`` and ``syslog`` are accepted but do nothing in this release (`#254 <https://github.com/roc-ops/gottp/issues/254>`_). As in TTP, an output without ``self`` returns its data unchanged, so add ``self`` (``returner="file, self"``) and write the result ``Parse`` returns yourself.

.. list-table:: Returners
   :widths: 10 90
   :header-rows: 1

   * - Returner
     - Description
   * - ``self`` ✅
     - Return result to calling function (default)
   * - ``terminal`` ✅
     - Print results to terminal screen
   * - ``file``
     - Save results to file. Does nothing in this release (#254)
   * - ``syslog``
     - Send results over UDP to Syslog server. Does nothing in this release (#254)

self
----

Default returner, data processed by output returned back to GoTTP for further processing, that way outputs can be chained to produce required results. Another use case is when GoTTP used as a module, results can be formatted and retrieved.

**Example:**

.. code-block:: xml

   <output format="json" returner="self"/>

terminal
--------

Results will be printed to terminal screen (stdout).

**Example:**

.. code-block:: xml

   <output format="json" returner="terminal"/>

file
----

.. note::

   In this release ``returner="file"`` writes no file (`#254 <https://github.com/roc-ops/gottp/issues/254>`_). As in
   TTP, the output returns its data unchanged (unless the returners include
   ``self``), so use ``returner="self"`` and write the result yourself. The
   compiler warns. The rest of this section describes TTP's returner.

Results will be saved to text file on local file system. One file will be produced per template to contain all the results for all the inputs and groups of this template.

**Supported returner attributes:**

* ``url`` - OS path to folder where file should be stored
* ``filename`` - Name of the file, can contain time formatters

**Time formatters for filename:**

* ``%Y`` - Year with century (e.g., 2019)
* ``%m`` - Month as decimal number [01,12]
* ``%d`` - Day of the month as decimal number [01,31]
* ``%H`` - Hour (24-hour clock) as decimal number [00,23]
* ``%M`` - Minute as decimal number [00,59]
* ``%S`` - Second as decimal number [00,61]

**Example:**

.. code-block:: xml

   <output format="json" returner="file" url="/path/to/output" filename="results_%Y-%m-%d_%H-%M-%S.json"/>

syslog
------

.. note::

   In this release ``returner="syslog"`` sends nothing (`#254 <https://github.com/roc-ops/gottp/issues/254>`_). As in
   TTP, the output returns its data unchanged (unless the returners include
   ``self``). The compiler warns. The rest of this section describes TTP's
   returner.

Results will be sent over UDP to Syslog server.

**Supported returner attributes:**

* ``host`` - Syslog server hostname or IP address
* ``port`` - Syslog server port (default: 514)
* ``facility`` - Syslog facility code
* ``severity`` - Syslog severity level

**Example:**

.. code-block:: xml

   <output format="json" returner="syslog" host="syslog.example.com" port="514"/>

