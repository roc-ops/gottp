Attributes
==========

Input attributes control how input data is loaded and processed.

name
----

``name="string"``

Uniquely identifies input within template. Default value is "Default_Input" and is used internally to store set of data that should be parsed by all groups.

**Example:**

.. code-block:: xml

   <input name="router_config" load="text">
   interface Loopback0
   </input>

groups
------

``groups="group1, group2, ... , groupN"``

Comma-separated string of group names that should be used to parse given input data. Default value is ``all``.

**Example:**

.. code-block:: xml

   <input name="config" groups="interfaces, vlans" load="text">
   ...
   </input>

load
----

``load="text"``

``load="text"`` makes the tag's text the input data. gottp doesn't yet read a
``python``, ``yaml`` or ``json`` body as input parameters, as TTP does
(`#246 <https://github.com/roc-ops/gottp/issues/246>`_).

**Example:**

.. code-block:: xml

   <input name="config" load="text">
   interface Loopback0
   </input>

url, extensions, filters
------------------------

``url="path"``, ``extensions="txt, log"``, ``filters="regex"``

In Python TTP these name the files or directories to load, filtered by
extension or by a regex on the file name. gottp reads these attributes but
doesn't load any files in this release
(`#246 <https://github.com/roc-ops/gottp/issues/246>`_,
`#94 <https://github.com/roc-ops/gottp/issues/94>`_). Pass the files' text to
``Parse`` instead.
