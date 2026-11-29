Dynamic Path
============

Dynamic paths allow group names to be formed using match variables, enabling flexible result structures.

Basic Dynamic Path
------------------

Use match variables in group names:

.. code-block:: xml

   <group name="interfaces.{{ interface }}">
   interface {{ interface }}
    ip address {{ ip }}
   </group>

This creates a dictionary where each interface name is a key. ``interface`` is removed from each record, since it is the key: ``{"interfaces": {"Loopback0": {"ip": "192.168.0.1"}}}``.

Complex Dynamic Paths
---------------------

Combine multiple variables:

.. code-block:: xml

   <group name="devices.{{ device }}.interfaces.{{ interface }}">
   device {{ device }} interface {{ interface }}
    mtu {{ mtu }}
   </group>

With this data:

.. code-block:: text

   device R1 interface Gi1
    mtu 1500
   device R1 interface Gi2
    mtu 9000
   device R2 interface Gi1
    mtu 1500

both gottp and Python TTP give a nested structure organized by device and
interface:

.. code-block:: json

   [
       {
           "devices": {
               "R1": {
                   "interfaces": {
                       "Gi1": {"mtu": "1500"},
                       "Gi2": {"mtu": "9000"}
                   }
               },
               "R2": {
                   "interfaces": {
                       "Gi1": {"mtu": "1500"}
                   }
               }
           }
       }
   ]

How a Record's Path Is Formed
-----------------------------

As in Python TTP, each record forms its own path when it is saved:

* The group name is split on ``.`` first, and each segment's ``*`` or ``**`` formatter is read before its variables are substituted. A value with a dot or a trailing ``*`` (``Bundle-Ether801.101``, ``lag-4:1629.*``) stays one key.
* A variable takes the record's own value, which is then removed from the record. Without one, it takes the value the same variable had in the last record saved with it in its path, then the input's variable: a template variable, a getter's result, or a value ``record`` or ``count(var=...)`` gave in the same input. A value recorded in an earlier input isn't used, as in TTP.
* A record whose path variable has no value is dropped, for example when ``del=``, a macro or a condition removed it.
* Variables are found per segment, as in TTP, with or without spaces inside the braces (``{{x}}`` or ``{{ x }}``). Two variables written without spaces in one segment (``{{x}}{{y}}``) read as one unknown variable, so the record is dropped; write ``{{ x }}{{ y }}``.

Path Character
--------------

Python TTP's template ``pathchar`` attribute changes the path separator. gottp
ignores it and always splits on ``.``
(`#239 <https://github.com/roc-ops/gottp/issues/239>`_). See
:doc:`../Template Tag/Template Tag`.
