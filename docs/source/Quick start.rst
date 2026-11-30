Quick start
===========

This guide will help you get started with GoTTP quickly.

Basic Example
-------------

Here's a simple example that parses interface configuration:

.. code-block:: go

   package main

   import (
       "encoding/json"
       "fmt"

       "github.com/roc-ops/gottp"
   )

   func main() {
       template := `
   <group name="interfaces">
   interface {{ interface }}
    ip address {{ ip }}/{{ mask }}
    description {{ description }}
   </group>
   `

       data := `
   interface Loopback0
    ip address 192.168.0.113/24
    description Router-id-loopback
   !
   interface Vlan778
    ip address 2002::fd37/124
    description CPE_Acces_Vlan
   !
   `

       // Compile template once
       compiled, err := gottp.CompileTemplate(template)
       if err != nil {
           panic(err)
       }

       // Use many times with different inputs - no reset needed
       result, err := compiled.Parse(gottp.Inputs{
           "Default_Input": data,
       }, nil, nil)
       if err != nil {
           panic(err)
       }

       out, _ := json.MarshalIndent(result, "", "  ")
       fmt.Println(string(out))
   }

Output (``json.MarshalIndent`` sorts the keys). ``Parse`` returns one result
per input; Python TTP's ``result()`` wraps that list once more, one item per
template:

.. code-block:: json

   [
     {
       "interfaces": [
         {
           "description": "Router-id-loopback",
           "interface": "Loopback0",
           "ip": "192.168.0.113",
           "mask": "24"
         },
         {
           "description": "CPE_Acces_Vlan",
           "interface": "Vlan778",
           "ip": "2002::fd37",
           "mask": "124"
         }
       ]
     }
   ]

Using Match Functions
---------------------

Match functions can transform extracted values:

.. code-block:: go

   template := `
   <group name="interfaces">
   interface {{ interface | upper }}
    ip address {{ ip }}
    description {{ description | strip }}
   </group>
   `
   
   // ... compile and parse as above

``upper`` and ``strip`` are Python's ``str`` methods, as in TTP. See
:doc:`Match Variables/Functions`.

Template lines match data lines one to one. An indented template line (here
`` ip address``) matches only data with exactly the same indent, and a greedy
capture keeps trailing spaces. See :doc:`Match Variables/Patterns`.

Using Group Functions
---------------------

Group functions can filter and process group results:

.. code-block:: go

   template := `
   <group name="interfaces" functions="contains('ip')">
   interface {{ interface }}
    ip address {{ ip }}
    description {{ description }}
   </group>
   `
   
   // Only records that have an 'ip' field are kept.
   // contains="ip" as an attribute does the same.

Using Inputs and Outputs
------------------------

You can define inputs and outputs in templates:

.. code-block:: go

   template := `
   <input name="config" load="text">
   interface Loopback0
    ip address 192.168.0.1/24
   </input>

   <group name="interfaces" input="config">
   interface {{ interface }}
    ip address {{ ip }}/{{ mask }}
   </group>

   <output format="json" returner="terminal"/>
   `

   compiled, err := gottp.CompileTemplate(template)
   if err != nil {
       panic(err)
   }

   result, err := compiled.Parse(nil, nil, nil)
   if err != nil {
       panic(err)
   }

``returner="terminal"`` prints the formatted output. ``Parse`` still returns
the results.

Python-Compatible API
---------------------

For easier migration from Python TTP, you can use the stateful API:

.. code-block:: go

   parser := gottp.NewParser()
   if err := parser.AddTemplate(template); err != nil {
       panic(err)
   }
   // data first, then the input name; the input goes to the templates
   // named "_root_template_" (gottp.AllTemplates: every one)
   if err := parser.AddInput(data, "Default_Input"); err != nil {
       panic(err)
   }
   if err := parser.Parse(); err != nil {
       panic(err)
   }
   result := parser.Result() // []interface{}, one item per template

   // Results add up across Parse calls, as in TTP; clear for next use
   parser.ClearInput()
   parser.ClearResult()

Saving and Loading Compiled Templates
--------------------------------------

A compiled template can be saved as bytes and loaded later. The format is
``"gob"``, ``"json"`` or ``"yaml"``:

.. code-block:: go

   // Compile and save
   compiled, err := gottp.CompileTemplate(template)
   if err != nil {
       panic(err)
   }
   saved, err := gottp.SaveCompiledTemplate(compiled, "gob")
   if err != nil {
       panic(err)
   }
   if err := os.WriteFile("template.gob", saved, 0o644); err != nil {
       panic(err)
   }

   // Load later
   saved, err = os.ReadFile("template.gob")
   if err != nil {
       panic(err)
   }
   loaded, err := gottp.LoadCompiledTemplate(saved, "gob")
   if err != nil {
       panic(err)
   }
   result, err := loaded.Parse(gottp.Inputs{"Default_Input": data}, nil, nil)

Checking a template
-------------------

Problems gottp can work around (an unknown function name, a ``|`` inside
quotes, a Python TTP function gottp doesn't support in ``functions=``) don't
stop the compile.
They are warnings:

.. code-block:: go

   for _, w := range compiled.GetWarnings() {
       log.Println("template warning:", w)
   }

Next Steps
----------

* Read the :doc:`Overview` for more details
* See :doc:`Differences from Python TTP` if you are porting TTP templates
* Check out :doc:`Match Variables/index` for available match functions
* See :doc:`Groups/index` for group functions
* Review :doc:`Writing templates/index` for template writing guides

