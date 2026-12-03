/**
 * Named inputs: the Input pane's tabs, one per input of the parse.
 *
 * The pure helpers check and change the inputs map ({name: text}, in tab
 * order) and say how the engine orders the inputs in its output. The
 * InputTabs class draws the tabs and gives each input its own Monaco model;
 * in library mode the tabs are the open parser's samples instead.
 *
 * Loaded as a plain script in the editor (window.EditorInputs) and as a
 * CommonJS module by editor/test/inputs.test.js.
 */
(function (root) {
    'use strict';

    const DEFAULT_INPUT = 'Default_Input';

    /**
     * The error text for an input name, or null when the name is good.
     * current is the input being renamed (it may keep its name).
     */
    function validateInputName(name, existing, current) {
        const n = typeof name === 'string' ? name : '';
        if (n.trim() === '') {
            return 'Name is empty';
        }
        if (n.trim() !== n) {
            return 'Name has leading or trailing spaces';
        }
        // gottp splits input= on commas; a quote or angle bracket would
        // break the template attribute that names the input.
        if (/[,"<>]/.test(n)) {
            return 'Name can\'t contain , " < or >';
        }
        if (n !== current && (existing || []).includes(n)) {
            return `An input named ${n} already exists`;
        }
        return null;
    }

    /** The smallest unused input_<n>, n ≥ 2. */
    function nextInputName(existing) {
        const have = new Set(existing || []);
        let n = 2;
        while (have.has(`input_${n}`)) {
            n++;
        }
        return `input_${n}`;
    }

    /** A new map with to in from's place, the order kept. */
    function renameInput(inputs, from, to) {
        const out = {};
        for (const [k, v] of Object.entries(inputs)) {
            out[k === from ? to : k] = v;
        }
        return out;
    }

    /** A copy of name, right after it, named <name>_copy, <name>_copy2, … */
    function duplicateInput(inputs, name) {
        let copy = `${name}_copy`;
        for (let i = 2; Object.prototype.hasOwnProperty.call(inputs, copy); i++) {
            copy = `${name}_copy${i}`;
        }
        const out = {};
        for (const [k, v] of Object.entries(inputs)) {
            out[k] = v;
            if (k === name) {
                out[copy] = v;
            }
        }
        return { inputs: out, name: copy };
    }

    /** A new map without name. The last input can't be deleted. */
    function deleteInput(inputs, name) {
        if (Object.keys(inputs).length <= 1) {
            throw new Error('The last input can\'t be deleted');
        }
        const out = {};
        for (const [k, v] of Object.entries(inputs)) {
            if (k !== name) {
                out[k] = v;
            }
        }
        return out;
    }

    /**
     * A saved inputs map, repaired: string texts under non-empty names, in
     * order, null as ''. Never empty, and never throws.
     */
    function normalizeSavedInputs(raw) {
        const out = {};
        if (raw && typeof raw === 'object' && !Array.isArray(raw)) {
            for (const [k, v] of Object.entries(raw)) {
                if (k === '') {
                    continue;
                }
                if (typeof v === 'string') {
                    out[k] = v;
                } else if (v === null) {
                    out[k] = '';
                }
            }
        }
        if (Object.keys(out).length === 0) {
            out[DEFAULT_INPUT] = '';
        }
        return out;
    }

    /** Whether any input="…" (or '…') attribute of the template lists name. */
    function templateMentionsInput(template, name) {
        const re = /\binput\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
        let m;
        while ((m = re.exec(String(template || ''))) !== null) {
            const list = m[1] !== undefined ? m[1] : m[2];
            if (list.split(',').some(s => s.trim() === name)) {
                return true;
            }
        }
        return false;
    }

    /**
     * The input whose result is item itemIndex of the output's outer array:
     * with no child templates, the output holds one item per input, in the
     * engine's order (engineInputOrder). null when that doesn't hold.
     */
    function inputAtOutputItem(inputNames, itemIndex, itemCount, hasChildTemplates) {
        if (hasChildTemplates || !Array.isArray(inputNames) || itemCount !== inputNames.length) {
            return null;
        }
        if (!Number.isInteger(itemIndex) || itemIndex < 0 || itemIndex >= inputNames.length) {
            return null;
        }
        return inputNames[itemIndex];
    }

    /** Compares two names as Go's sort.Strings does: by code point (UTF-8 bytes). */
    function compareNames(a, b) {
        const x = Array.from(a, c => c.codePointAt(0));
        const y = Array.from(b, c => c.codePointAt(0));
        for (let i = 0; i < x.length && i < y.length; i++) {
            if (x[i] !== y[i]) {
                return x[i] - y[i];
            }
        }
        return x.length - y.length;
    }

    /**
     * The order the engine parses the inputs in, which is the order of the
     * output's outer items (internal/compiled/orchestrator.go, mapDatums
     * and collectDatums): the template's <input> tags first (a load="text"
     * tag with data gives a datum even when not passed), then the names in
     * the top-level groups' input=, group by group, then the other passed
     * names sorted. compiled is the compiled template (or its JSON text);
     * without one the names come back sorted.
     */
    function engineInputOrder(compiled, names) {
        let c = compiled;
        if (typeof c === 'string') {
            try {
                c = JSON.parse(c);
            } catch (err) {
                c = null;
            }
        }
        const passed = new Set(names || []);
        const order = [];
        const seen = new Set();
        const add = (n) => {
            if (!seen.has(n)) {
                seen.add(n);
                order.push(n);
            }
        };
        if (c && typeof c === 'object') {
            for (const t of Array.isArray(c.Inputs) ? c.Inputs : []) {
                if (t && typeof t.Name === 'string' && (passed.has(t.Name) || (t.Load === 'text' && t.Data))) {
                    add(t.Name);
                }
            }
            for (const g of Array.isArray(c.Groups) ? c.Groups : []) {
                if (!g || g.IsNested || typeof g.Input !== 'string') {
                    continue;
                }
                for (const n of g.Input.split(',')) {
                    const name = n.trim();
                    if (name && passed.has(name)) {
                        add(name);
                    }
                }
            }
        }
        for (const n of Array.from(passed).sort(compareNames)) {
            add(n);
        }
        return order;
    }

    const api = {
        DEFAULT_INPUT,
        validateInputName,
        nextInputName,
        renameInput,
        duplicateInput,
        deleteInput,
        normalizeSavedInputs,
        templateMentionsInput,
        inputAtOutputItem,
        compareNames,
        engineInputOrder,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorInputs = api;
    }
})(typeof window !== 'undefined' ? window : this);
