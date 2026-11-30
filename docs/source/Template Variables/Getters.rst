Getters
=======

Getter functions
----------------

A ``<vars>`` variable whose value is the name of one of Python TTP's variable getters takes the getter's result for each input, before the input's functions run:

.. list-table::
   :widths: 25 75
   :header-rows: 1

   * - Value
     - Result
   * - ``gethostname``
     - The device's hostname, from the first prompt in the input's text, tried in TTP's order: Nokia SR OS (``A:host>``, ``*A:host#``), IOS-XR (``RP/0/4/CPU0:host#``), privileged IOS (``host#``), Junos (``user@host>``), Huawei (``<host>``), IOS exec (``host>``) and FortiGate (``host (Default) #``). A prompt must start a line. Without one the variable is undefined for that input.
   * - ``getfilename``
     - The path of the file the input was read from (an ``<input>``'s ``url``, a group's ``input=``), as the template names it, after its ``base_path``; ``text_data`` for text data, such as data passed to ``Parse``.
   * - ``get_time``, ``get_date``, ``get_timestamp``, ``get_timestamp_ms``, ``get_timestamp_iso``, ``get_time_ns``
     - The current time: ``%H:%M:%S``, ``%Y-%m-%d``, ``%Y-%m-%d %H:%M:%S``, the same with ``.`` and milliseconds, an ISO 8601 UTC timestamp, and nanoseconds since the epoch (an integer).

The result is a variable like any other: a dynamic path (``<group name="{{ hostname }}.interfaces">``), ``set("hostname")`` and a ``<vars name>`` tag's results all see it. A group whose path uses an undefined getter variable is dropped, as in TTP. As in TTP, a template picks its getters when it is created, from its ``<vars>`` and the variables it is created with: ``CompileOptions.Vars``, and with ``PythonParser`` ``ParserOptions.Vars`` and ``AddVars`` before ``AddTemplate`` (TTP's ``ttp(vars=...)``), unless the template's ``<vars>`` sets the name. A variable passed to ``Parse`` (its ``vars`` or ``ParseOptions.Vars``) is kept as written and overrides a getter of the same name; a value ``AddVars`` adds after ``AddTemplate`` is kept as written, but a getter of that name still runs, and the value is used only for an input the getter finds nothing in, as TTP's ``add_vars`` does. With ``PythonParser`` a custom getter (``AddFunction(fn, "variable", name)``) is a getter only for templates added after it.

.. code-block:: xml

   <vars name="info">
   hostname = "gethostname"
   </vars>
   <group name="{{ hostname }}.ifs.{{ intf }}">
   interface {{ intf }}
    description {{ desc }}
   </group>

On ``r1#show run`` followed by an interface, this gives ``{"info": {"hostname": "r1"}, "r1": {"ifs": {"Gi1": {"desc": "up"}}}}``.

Variables in macros
-------------------

A macro reads the template variables, the getters' values and the values
``record`` saved for the input in ``_ttp_["vars"]``, and the values ``record``
and ``count(globvar=...)`` saved during the parse in ``_ttp_["global_vars"]``,
as in Python TTP (`#206 <https://github.com/roc-ops/gottp/issues/206>`_). Both
are read-only in gottp.

.. code-block:: xml

   <macro>
   def add_host(data):
       data["host"] = _ttp_["vars"].get("hostname", "unknown")
       return data
   </macro>

Recording Variables
-------------------

Variables can be recorded during parsing using the ``record`` match function or ``record`` group function.

**Example:**

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface | record("last_interface") }}
    ip address {{ ip }}
   </group>

The recorded variable ``last_interface`` can then be accessed in other groups (and in macros, through ``_ttp_["vars"]``). As in Python TTP, ``record`` writes two places:

* the input's variables, which dynamic paths, ``<vars name>`` results and the group functions ``equal``, ``contains_val`` and ``exclude_val`` read for the rest of that input;
* the parse-wide recorded variables, which group defaults (``set()`` on a line without text, ``default=``), and the group functions ``set`` and ``sformat`` read in later inputs too.

Reading variables into records
------------------------------

The ``set`` group function copies a variable into each record. The variable's
name comes first, then the field:

.. code-block:: xml

   <vars>
   default_vrf = "default"
   </vars>

   <group name="interfaces" set="default_vrf, vrf">
   interface {{ interface }}
    ip address {{ ip }}
   </group>
