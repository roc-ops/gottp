Groups
======

Groups are the core component of GoTTP together with match variables. A group is a collection of regular expressions derived from a template. Groups are denoted using XML group tags (``<g>``, ``<grp>``, ``<group>``) and can be nested to form hierarchy. Parsing results for each group are combined into a single datum - dictionary, that dictionary is merged with bigger set of results data.

As GoTTP was developed primarily for parsing semi-structured configuration data of various network elements, groups concept stems from the fact that majority of configuration data can be divided in distinctive pieces of information, each of which can denote particular property or feature configured on device, moreover, it is not uncommon that these pieces of information can be broken down into even smaller pieces of repetitive data. GoTTP helps to combine regular expressions in groups for the sake of parsing small, repetitive pieces of text data.

Example
-------

For example, this is how industry standard CLI configuration data for interfaces might look like::

    interface Vlan163
     description [OOB management]
     ip address 10.0.10.3 255.255.255.0
    !
    interface GigabitEthernet6/41
     description [uplink to core]
     ip address 192.168.10.3 255.255.255.0

It is easy to notice that there is a lot of data which is the same and there is a lot of information which is different as well, if we would say that overall device's interfaces configuration is a collection of repetitive data, with interfaces being a smallest available datum, we can outline it in GoTTP template below and use it parse valuable information from text data::

    <group name="interfaces">
    interface {{ interface }}
     description {{ description | PHRASE }}
     ip address {{ ip }} {{ mask }}
    </group>

After parsing this configuration data with that template results will be::

    [
        {
            "interfaces": [
                {
                    "description": "[OOB management]",
                    "interface": "Vlan163",
                    "ip": "10.0.10.3",
                    "mask": "255.255.255.0"
                },
                {
                    "description": "[uplink to core]",
                    "interface": "GigabitEthernet6/41",
                    "ip": "192.168.10.3",
                    "mask": "255.255.255.0"
                }
            ]
        }
    ]

As a result each interfaces group produced separate dictionary and all interfaces dictionaries were combined in a list under *interfaces* key which is derived from group name.

Tags inside a group
-------------------

As in Python TTP, every tag inside a group is a child group, whatever its name: ``<output name="x">``, ``<input>``, ``<vars>``, ``<lookup>``, ``<macro>``, ``<doc>`` and ``<template>`` inside a group are child groups, with their ``name=`` as the path, and their other attributes are group attributes (see :doc:`Attributes`).

gottp reads some tags inside a group as text instead, with a warning, so a template line can match data that looks like markup:

* a tag TTP doesn't know (``<td>{{ v }}</td>``, ``<b>``, ``<svg>``, ``<br/>``). TTP reads it as a child group whose lines match on their own, so ``<td>{{ v }}</td>`` in TTP matches every line;
* a short tag name other than ``<g>`` and ``<grp>`` (``<i>``, ``<in>``, ``<o>``, ``<out>``, ``<v>``), or a TTP tag name not in lower case other than a group's (``<Output>``, ``<INPUT>``), which TTP reads as a child group. Write the long, lower-case name (``<output>``) for a child group.

A tag that closes itself (``<group name="x"/>``) is a child group that matches nothing; TTP fails to load such a template.

A child tag must be closed by its own end tag. An ``<input>`` inside a group without ``</input>``, closed instead by the group's ``</group>``, or a ``<group>`` without ``</group>``, fails the compile with an error naming the tag and its line, as TTP fails to load the template (``mismatched tag``). Tag names in the body of a top-level ``<doc>``, ``<macro>``, ``<input>``, ``<vars>``, ``<lookup>`` or ``<output>`` are text, so ``<group>`` as a word in documentation or macro code is fine in gottp, though TTP fails to load it.

Group Reference
---------------

.. toctree::
   :maxdepth: 2

   Attributes
   Functions

