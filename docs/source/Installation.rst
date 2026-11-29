Installation
============

GoTTP is a Go module. Install it with the standard Go tools.

Prerequisites
-------------

* Go 1.24 or later (see ``go.mod``).

Adding GoTTP to a module
------------------------

.. code-block:: bash

   go get github.com/roc-ops/gottp@latest

This adds a line like this to your ``go.mod``:

.. code-block:: text

   require github.com/roc-ops/gottp v0.1.14

Dependencies
------------

``go get`` fetches these for you:

* `starlark-go <https://github.com/google/starlark-go>`_: Starlark macros (the default macro language)
* `goja <https://github.com/dop251/goja>`_: JavaScript macros
* `goyang <https://github.com/openconfig/goyang>`_: YANG validation
* `yaml.v3 <https://gopkg.in/yaml.v3>`_: YAML inputs, lookups and saved templates
* `pongo2 <https://github.com/flosch/pongo2>`_: the ``jinja2`` output formatter (not working yet, `#80 <https://github.com/roc-ops/gottp/issues/80>`_)
* `excelize <https://github.com/xuri/excelize>`_: the ``excel`` output formatter, linked only by programs that import ``github.com/roc-ops/gottp/excel`` (see :doc:`Outputs/Formatters`)

GoTTP needs no CGO and no Python at run time.

Python macros (not buildable in this release)
---------------------------------------------

The ``python`` build tag (``go build -tags python``) was meant to run macros in
CPython through CGO. It doesn't compile in this release
(`#104 <https://github.com/roc-ops/gottp/issues/104>`_). You don't need it to
run TTP macros: a ``<macro>`` without a ``language`` attribute runs as
Starlark, which accepts most Python macro code. See :doc:`Macro Tag/Macro Tag`.

Checking the install
--------------------

.. code-block:: go

   package main

   import (
       "fmt"

       "github.com/roc-ops/gottp"
   )

   func main() {
       compiled, err := gottp.CompileTemplate("interface {{ name }}")
       if err != nil {
           panic(err)
       }
       result, err := compiled.Parse(gottp.Inputs{"Default_Input": "interface Lo0"}, nil, nil)
       fmt.Println(result, err) // [map[name:Lo0]] <nil>
   }
