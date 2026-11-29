How to Produce Time Series Data with GoTTP
==========================================

This guide shows how to add timestamps to records.

Timestamp getters
-----------------

A ``<vars>`` variable whose value is a getter name takes the current time for
each input (see :doc:`../Template Variables/Getters`). A ``set()`` line copies
it into every record:

.. code-block:: xml

   <vars>
   collected_at = "get_timestamp_iso"
   </vars>

   <group name="metrics">
   interface {{ interface }}
    packets: {{ packets | to_int }}
    {{ timestamp | set("collected_at") }}
   </group>

On ``interface Gi1`` / `` packets: 42`` this gives
``{"interface": "Gi1", "packets": 42, "timestamp": "2026-11-29T13:33:42.778595+00:00"}``,
as in TTP. The other getters are ``get_time``, ``get_date``, ``get_timestamp``,
``get_timestamp_ms`` and ``get_time_ns``.

Starlark macros can't ``import time``, so use a getter rather than a macro.

A fixed timestamp
-----------------

To stamp records with a time you choose, pass it as a variable (in
``<vars>``, ``Parse``'s ``vars`` or ``ParseOptions.Vars``) and copy it with the
``set`` group function:

.. code-block:: xml

   <vars>
   collection_time = "2024-01-01T12:00:00Z"
   </vars>

   <group name="metrics" set="collection_time, collection_time">
   interface {{ interface }}
    packets: {{ packets | to_int }}
   </group>

Each record gets ``"collection_time": "2024-01-01T12:00:00Z"``.
