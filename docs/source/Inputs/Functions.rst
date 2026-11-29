Functions
=========

Input functions can be used to process input data before parsing.

GoTTP supports the following input functions:

* **extract_commands** - Keep only the output of given commands
* **test** - Test function for debugging
* **macro** - Run input data through macro functions
* **functions** - Pipe-separated list of input functions

As in Python TTP, the ``extract_commands``, ``functions`` and ``macro`` attributes run in the order the ``<input>`` tag gives them.

extract_commands
----------------

``extract_commands="command1, command2, ..."``

Keeps only the output of the given commands, as Python TTP does. It finds the
hostname in the data's first device prompt (as the ``gethostname`` getter
does: ``router1#``, ``router1>``, ``RP/0/RSP0/CPU0:router1#``,
``user@router1>``, ...), and for each command, in the order given, the first
prompt line ``hostname#command`` (or ``>``) and the lines after it up to the
next prompt. The data is replaced by those parts. Without a prompt, or when no
command is found, the data is kept whole.

As in TTP, a command is a regex: ``.`` matches any character, and a ``|`` (as
in ``show run | section interface``) splits the regex, so escape it
(``show run \| section interface``). The prompt's hostname goes in the
regex as it is too, not escaped, so a ``.`` in it (``r1.lab#``) matches any
character, as in TTP.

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

