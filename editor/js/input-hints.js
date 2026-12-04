/**
 * Input hints: which input the Output pane and each problem belong to
 * (#566), and inputs that look like captures of the same command (#567).
 *
 * - outputLabel is the sticky label at the top of the Output pane: the
 *   input shown in the Input pane, as "Output — input <n>: <name>", with
 *   its command when it has one. None with one input.
 * - problemChip is the chip on a Problems row: the input it came from, or
 *   "template" for a problem about the template itself (compile, macro,
 *   YANG with no input line, Generate and library rules with no input:
 *   allowlist, provenance, <doc>, XML), or "output" for a difference from
 *   the approved output. None with one input.
 * - sameCommandGroups finds inputs that look like captures of the same
 *   command; mergeInputs and retargetTemplateInputs merge them into one.
 *
 * Every function here is pure. Loaded as a plain script in the editor
 * (window.EditorInputHints) and as a CommonJS module by
 * editor/test/input-hints.test.js.
 */
(function (root) {
    'use strict';

    const has = (o, k) => Object.prototype.hasOwnProperty.call(o, k);

    /**
     * outputLabel is the Output pane's label for the shown input: {text,
     * index} (index 0-based in names), or null with fewer than two inputs
     * or when active isn't one of them. commands maps an input name to its
     * command, when it has one (a multi-input parser's declared inputs).
     */
    function outputLabel(names, active, commands) {
        const list = Array.isArray(names) ? names : [];
        const i = list.indexOf(active);
        if (list.length < 2 || i < 0) {
            return null;
        }
        const cmd = commands && has(commands, active) && commands[active] ? String(commands[active]) : '';
        return {
            text: `Output — input ${i + 1}: ${active}${cmd && cmd !== active ? ` (${cmd})` : ''}`,
            index: i,
        };
    }

    /**
     * problemChip is a Problems row's chip, or null with fewer than two
     * inputs:
     *   {kind: 'input', input, index, text, title}: the problem is on one
     *     of names (index 0-based), at p.line when it has one;
     *   {kind: 'template', text: 'template', title}: about the template
     *     itself;
     *   {kind: 'output', text: 'output', title}: a difference from the
     *     approved output (it has a JSON Pointer, no input).
     * A problem naming an input that isn't one of names (a library
     * single-command parser's sample, a multi-input parser's sample set)
     * is treated as having none.
     */
    function problemChip(p, names) {
        const list = Array.isArray(names) ? names : [];
        if (list.length < 2 || !p) {
            return null;
        }
        const i = p.input ? list.indexOf(p.input) : -1;
        if (i >= 0) {
            return {
                kind: 'input', input: p.input, index: i, text: p.input,
                title: `Input ${i + 1}: ${p.input}. Open it${p.line ? ` at line ${p.line}` : ''}`,
            };
        }
        if (p.kind === 'diff') {
            return { kind: 'output', text: 'output', title: 'A difference from the approved output. Show it' };
        }
        return { kind: 'template', text: 'template', title: 'About the template itself, not one input. Show it' };
    }

    // ---- Same-command inputs (#567) ------------------------------------

    /** norm lowercases s and collapses its whitespace. */
    function norm(s) {
        return String(s || '').trim().replace(/\s+/g, ' ').toLowerCase();
    }

    /**
     * A device prompt with the command typed after it: "R1#show ip route",
     * "edge-1> show version", "user@host> show route". The prompt is a
     * word (no spaces) ending in # or >.
     */
    const PROMPT_LINE = /^[\w.@:/()~-]+[#>]\s*(\S.*)$/;

    /**
     * firstLineKey is what an input's first non-blank line says about its
     * command, or null when it says too little:
     *   - a prompt line ("R1#show ip route") gives the command after the
     *     prompt: "cmd:show ip route";
     *   - another line gives "line:" and the line, lowercased, whitespace
     *     collapsed and every run of digits made 0 (so "Total 12 routes"
     *     and "Total 7 routes" agree). A line shorter than 8 characters or
     *     with no letter ("{", "----") gives null: too common to tell.
     */
    function firstLineKey(text) {
        const line = String(text || '').split('\n').find(l => l.trim() !== '');
        if (line === undefined) {
            return null;
        }
        const t = line.trim();
        const pm = PROMPT_LINE.exec(t);
        if (pm && /[a-z]/i.test(pm[1])) {
            return `cmd:${norm(pm[1])}`;
        }
        const n = norm(t).replace(/\d+/g, '0');
        if (n.length < 8 || !/[a-z]/.test(n)) {
            return null;
        }
        return `line:${n}`;
    }

    /**
     * commandKey is the key two inputs share when they look like captures
     * of the same command, or null:
     *   1. an input with a command (and maybe a platform) is keyed on them,
     *      case and whitespace aside: the same platform and command, or the
     *      same command with no platform on either;
     *   2. otherwise, on its first non-blank line (firstLineKey): a prompt
     *      line's command, or a near-identical line.
     * An input with no text and no command has no key: an empty tab is not
     * a capture.
     */
    function commandKey(input) {
        if (!input) {
            return null;
        }
        if (input.command && norm(input.command)) {
            return `cmd:${norm(input.command)}${input.platform ? `|${norm(input.platform)}` : ''}`;
        }
        return firstLineKey(input.text);
    }

    /**
     * sameCommandGroups is the inputs that look like captures of the same
     * command (commandKey): groups of two or more names, each in the
     * inputs' order, the groups in the order of their first input.
     * inputs: [{name, text, command?, platform?}].
     */
    function sameCommandGroups(inputs) {
        const byKey = new Map();
        for (const input of Array.isArray(inputs) ? inputs : []) {
            const k = commandKey(input);
            if (k === null) {
                continue;
            }
            if (!byKey.has(k)) {
                byKey.set(k, []);
            }
            byKey.get(k).push(input.name);
        }
        return Array.from(byKey.values()).filter(g => g.length >= 2);
    }

    /** groupKey is a stable key for a group (to remember it was dismissed). */
    function groupKey(group) {
        return JSON.stringify((group || []).slice().sort());
    }

    /**
     * mergeInputs merges the named inputs into the first of them, in its
     * place: its text is every capture, in tab order, each kept whole with
     * one blank line between them, so each stays a run of sample lines of
     * the one input. The other inputs go. Returns {inputs, name}.
     */
    function mergeInputs(inputs, names) {
        const list = (names || []).filter(n => has(inputs, n));
        if (list.length < 2) {
            throw new Error('Merging needs two or more inputs');
        }
        const keep = list[0];
        const drop = new Set(list.slice(1));
        const text = list
            .map(n => String(inputs[n] || '').replace(/\s+$/, ''))
            .filter(t => t !== '')
            .join('\n\n');
        const out = {};
        for (const [k, v] of Object.entries(inputs)) {
            if (k === keep) {
                out[k] = text === '' ? '' : `${text}\n`;
            } else if (!drop.has(k)) {
                out[k] = v;
            }
        }
        return { inputs: out, name: keep };
    }

    /**
     * retargetTemplateInputs rewrites every input="…" (or '…') attribute
     * of template so that a name in from reads to instead, listed once:
     * after a merge the groups that read a merged input read the merged
     * one. The rest of the template is unchanged.
     */
    function retargetTemplateInputs(template, from, to) {
        const gone = new Set(from || []);
        return String(template || '').replace(/\binput(\s*=\s*)(?:"([^"]*)"|'([^']*)')/g, (all, eq, dq, sq) => {
            const q = dq !== undefined ? '"' : '\'';
            const parts = (dq !== undefined ? dq : sq).split(',');
            if (!parts.some(s => gone.has(s.trim()))) {
                return all;
            }
            const out = [];
            for (const part of parts) {
                const name = gone.has(part.trim()) ? to : part.trim();
                if (!out.includes(name)) {
                    out.push(name);
                }
            }
            return `input${eq}${q}${out.join(',')}${q}`;
        });
    }

    const api = {
        outputLabel,
        problemChip,
        firstLineKey,
        commandKey,
        sameCommandGroups,
        groupKey,
        mergeInputs,
        retargetTemplateInputs,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorInputHints = api;
    }
})(typeof window !== 'undefined' ? window : this);
