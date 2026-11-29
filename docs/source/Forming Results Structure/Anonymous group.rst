Anonymous Group
===============

Anonymous groups are groups without a ``name`` attribute.

A child group without a name is saved at its parent's path, as separate
records next to the parent's, not merged into the parent's record (as in
Python TTP; gottp since v0.1.14, `#89 <https://github.com/roc-ops/gottp/issues/89>`_).
To merge a child's values into the parent's record, name it ``_`` (see
:doc:`Null path name attribute`).

Usage
-----

.. code-block:: xml

   <group name="interfaces">
   interface {{ interface }}
    <group>
    ip address {{ ip }}
    </group>
   </group>

On ``interface Loopback0`` / `` ip address 192.168.0.1`` / ``interface Vlan100``
/ `` ip address 10.0.0.1``, TTP and gottp give:

.. code-block:: json

   {
     "interfaces": [
       {"interface": "Loopback0"},
       {"ip": "192.168.0.1"},
       {"interface": "Vlan100"},
       {"ip": "10.0.0.1"}
     ]
   }

Nested Anonymous Groups
-----------------------

The same holds at every depth. With a nested anonymous group for
``description {{ description }}``, each level's record is one more item in
``interfaces``: ``[{"interface": "Lo0"}, {"ip": "1.1.1.1"}, {"description": "d"}]``.


Top-Level Anonymous Group
-------------------------

A top-level group without a ``name``, and the implicit group gottp creates for a template with no group tags at all, give each input's result as a list of matches, as Python TTP does:

.. code-block:: xml

   <group>
   interface {{ interface }}
   </group>

With the input ``interface Lo0`` / ``interface Lo1``, ``NewParser().Result()`` is:

.. code-block:: json

   [[[{"interface": "Lo0"}, {"interface": "Lo1"}]]]

The outer list has one item per template and the next one item per input; the innermost list is the input's matches. ``CompiledTemplate.Parse`` returns the template's result, ``[[{"interface": "Lo0"}, {"interface": "Lo1"}]]``.

- An unnamed ``<group>`` always gives a list, even for one match: ``[[{"interface": "Lo0"}]]``.
- A template with no XML tags at all (for example just ``interface {{ interface }}``) is an implicit group named ``_anonymous_``, as in Python TTP. One match gives a dict, ``[{"interface": "Lo0"}]``, and several give a list.
- With any tag in the template (``<vars>``, ``<macro>``, ``<doc>``, ``<input>``, ``<lookup>``, ``<group>``, or a ``<template>`` with tags inside), text outside any ``<group>`` is ignored, as in Python TTP: the result is ``{}``. ``CompiledTemplate.GetWarnings()`` names the first ignored line. Put the text in a ``<group>`` to parse it. An ``<extend>`` of a template that is only text adds that text to the template's own, so a template whose only tags are such extends still gets the implicit group. A nested ``<template>`` (inside another one) never does: Python TTP ignores its text too.
- Each input keeps its own result: with a second input ``interface Lo2`` the result is ``[[{"interface": "Lo0"}, {"interface": "Lo1"}], [{"interface": "Lo2"}]]``.
- Results of named top-level groups in the same input are added to the list as one more item. With a ``<group name="host">`` for ``hostname {{ name }}`` next to the anonymous group (inside ``<template>``) and the input line ``hostname r1``: ``[[{"interface": "Lo0"}, {"interface": "Lo1"}, {"host": {"name": "r1"}}]]``.
- An input with no anonymous match gives just its other results (``{}`` when there are none).
- With ``<template results="per_template">``, the matches of all inputs form one list: ``[{"interface": "Lo0"}, {"interface": "Lo1"}, {"interface": "Lo2"}]``.
