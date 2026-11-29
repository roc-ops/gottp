Functions
=========

Input functions can be used to process input data before parsing.

GoTTP supports the following input functions:

* **extract_commands** - Keep only the output of given commands (a no-op in gottp, #211)
* **test** - Test function for debugging
* **macro** - Run input data through macro functions
* **functions** - Pipe-separated list of input functions

As in Python TTP, the ``extract_commands``, ``functions`` and ``macro`` attributes run in the order the ``<input>`` tag gives them.

extract_commands
----------------

``extract_commands="command1, command2, ..."``

In Python TTP, keeps only the output of the given commands, found by the
device prompt in the data. In gottp it is a no-op: the data is parsed whole
(`#211 <https://github.com/roc-ops/gottp/issues/211>`_).

**Example:**

.. code-block:: xml

   <input load="text" extract_commands="show interfaces">
   router1#show interfaces
   GigabitEthernet0/0 is up, line protocol is up
   router1#show version
   Version 15.1
   </input>

test
----

``test=""``

Test function that prints information about input data (for debugging).

functions attribute
-------------------

``functions="function1('args') | function2('args')"``

Pipe-separated list of input functions to apply in order.

macro
-----

``macro="name"``

Runs the input data through one macro, as ``functions="macro('name')"`` does. As in Python TTP, ``macro=""`` and ``macro="a, b"`` fail the compile; use ``functions="macro('a') | macro('b')"`` to run several. The macro's result replaces the data; ``True`` or ``None`` keeps it, and ``False`` keeps it and stops the input's other functions.

