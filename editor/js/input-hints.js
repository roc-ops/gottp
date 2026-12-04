/**
 * Input hints: which input the Output pane and each problem belong to
 * (#566), and inputs that look like captures of the same command (#567).
 *
 * - outputLabel is the sticky label at the top of the Output pane: the
 *   input the Input pane shows and which item of the output's list is its
 *   result, as "Input <name> → output item <n> of <total>", in the
 *   engine's order, with its command when it has one. None with one input.
 * - problemChip is the chip on a Problems row: the input it came from, or
 *   "template" for a problem about the template itself (compile, macro,
 *   YANG with no input line, Generate and library rules with no input:
 *   allowlist, provenance, <doc>, XML), or "output" for a difference from
 *   the approved output. None with one input.
 * - sameCommandGroups finds inputs that look like captures of the same
 *   command; mergeInputs and retargetTemplate merge them into one.
 *
 * Every function here is pure. Loaded as a plain script in the editor
 * (window.EditorInputHints) and as a CommonJS module by
 * editor/test/input-hints.test.js.
 */
(function (root) {
    'use strict';

    const has = (o, k) => Object.prototype.hasOwnProperty.call(o, k);

    /**
     * outputLabel is the Output pane's label for the shown input, or null
     * with fewer than two inputs or when active isn't one of them:
     * {text, index, item, total}. index is active's place in names (tab
     * order). The output's list has one item per input in order, the
     * order the engine parsed the inputs in (EditorInputs.engineInputOrder:
     * <input> tags, then input=, then the rest sorted), which isn't the
     * tabs' order; item (0-based) and total are active's place in it and
     * its length:
     *   - "Input a → output item 2 of 3" when order has active;
     *   - "Input a → not in the last output; process to see it" when the
     *     last parse (order) didn't have it (added or renamed since);
     *   - "Input a" with no order (no parse yet, or child templates, whose
     *     items aren't one per input).
     * commands maps an input name to its command, when it has one (a
     * multi-input parser's declared inputs).
     */
    function outputLabel(names, active, commands, order) {
        const list = Array.isArray(names) ? names : [];
        const i = list.indexOf(active);
        if (list.length < 2 || i < 0) {
            return null;
        }
        const cmd = commands && has(commands, active) && commands[active] ? String(commands[active]) : '';
        const head = `Input ${active}${cmd && cmd !== active ? ` (${cmd})` : ''}`;
        if (!Array.isArray(order)) {
            return { text: head, index: i, item: null, total: null };
        }
        const item = order.indexOf(active);
        if (item < 0) {
            return { text: `${head} → not in the last output; process to see it`, index: i, item: null, total: null };
        }
        return { text: `${head} → output item ${item + 1} of ${order.length}`, index: i, item, total: order.length };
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
     * "edge-1> show version", "user@host> show route",
     * "RP/0/RSP0/CPU0:edge-3#show version". The prompt is a word (no
     * spaces) that starts with a letter or digit and ends in # or >; the
     * command starts with a letter. A URL ("http://x/abc>def") is not a
     * prompt (isPrompt).
     */
    const PROMPT_LINE = /^([A-Za-z0-9][\w.@:/()~-]*)[#>]\s*([A-Za-z].*)$/;

    /** promptCommand is the command typed after a prompt on line t, or null. */
    function promptCommand(t) {
        const m = PROMPT_LINE.exec(t);
        if (!m || m[1].includes('://')) {
            return null;
        }
        return m[2];
    }

    /**
     * A line that starts a legend many commands print the same way:
     * "Codes: L - local, C - connected…", "Status codes: s suppressed…",
     * "Origin codes: i - IGP…". Its indented lines after it are part of it.
     */
    const LEGEND_LINE = /^(?:[a-z][\w /-]{0,30}\s)?codes\s*:/i;

    /**
     * isHeaderLine is whether a (trimmed) line is a header many commands
     * share, so says nothing about which one ran: an XML line
     * ("<rpc-reply xmlns=…>", "<?xml …>"), a JSON bracket line, a BGP table
     * header ("BGP table version is …", "BGP router identifier …"), or a
     * line with too little in it (shorter than 8 characters, or no letter:
     * "{", "----").
     */
    function isHeaderLine(t) {
        if (/^[<{}[\]]/.test(t)) {
            return true;
        }
        if (/^bgp (table version|router identifier)\b/i.test(t)) {
            return true;
        }
        return t.length < 8 || !/[a-z]/i.test(t);
    }

    /** How many non-blank lines textKey reads: a capture's command is near its top. */
    const KEY_SCAN_LINES = 12;

    /**
     * textKey is what an input's text says about its command, or null when
     * it says too little. Of its first non-blank lines:
     *   - a prompt line ("R1#show ip route") gives the command after the
     *     prompt: "cmd:show ip route", even after a header line;
     *   - otherwise the first two lines that aren't headers (isHeaderLine,
     *     or a legend: LEGEND_LINE and the indented lines after it) give
     *     "line:" and the two, each lowercased, whitespace collapsed and
     *     every run of digits made 0 (so "Total 12 routes" and "Total 7
     *     routes" agree). One such line is not enough: a shared first line
     *     ("Codes: …", "<rpc-reply …>", a table header) is too common.
     */
    function textKey(text) {
        const evidence = [];
        let inLegend = false;
        let read = 0;
        for (const line of String(text || '').split('\n')) {
            const t = line.trim();
            if (t === '') {
                inLegend = false; // a blank line ends a legend
                continue;
            }
            if (++read > KEY_SCAN_LINES) {
                break;
            }
            const cmd = promptCommand(t);
            if (cmd !== null) {
                return `cmd:${norm(cmd)}`;
            }
            if (inLegend && /^\s/.test(line)) {
                continue;
            }
            inLegend = LEGEND_LINE.test(t);
            if (inLegend || isHeaderLine(t) || evidence.length >= 2) {
                continue;
            }
            evidence.push(norm(t).replace(/\d+/g, '0'));
        }
        return evidence.length >= 2 ? `line:${evidence.join('\n')}` : null;
    }

    /**
     * commandKey is the key two inputs share when they look like captures
     * of the same command, or null:
     *   1. an input with a command (and maybe a platform) is keyed on them,
     *      case and whitespace aside: the same platform and command, or the
     *      same command with no platform on either;
     *   2. otherwise, on its text (textKey): a prompt line's command, or
     *      its first two non-header lines, near-identical.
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
        return textKey(input.text);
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

    /**
     * inputTags is the template's <input> tags (and their short forms
     * <in> and <i>) that have a name= attribute: [{start, end, name,
     * nameAttr, groupsAttr, attrs, body}]. start..end is the whole tag, its
     * end tag included; nameAttr and groupsAttr are {start, end, value,
     * quote} (end past the closing quote, start at the space before it),
     * groupsAttr null when the tag has none. An <i> with no name= (italic
     * text in a data line) isn't one.
     */
    function inputTags(template) {
        const out = [];
        const re = /<(input|in|i)(\s[^<>]*?)?(\/?)>/g;
        let m;
        while ((m = re.exec(template)) !== null) {
            const attrText = m[2] || '';
            const attrBase = m.index + 1 + m[1].length;
            const attrs = {};
            const are = /(\s+)([\w:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')/g;
            let a;
            while ((a = are.exec(attrText)) !== null) {
                attrs[a[2]] = {
                    start: attrBase + a.index,
                    end: attrBase + a.index + a[0].length,
                    value: a[3] !== undefined ? a[3] : a[4],
                    quote: a[3] !== undefined ? '"' : '\'',
                };
            }
            if (!attrs.name) {
                continue;
            }
            let end = m.index + m[0].length;
            let body = '';
            if (m[3] !== '/') {
                const close = template.indexOf(`</${m[1]}>`, end);
                if (close < 0) {
                    continue;
                }
                body = template.slice(end, close);
                end = close + m[1].length + 3;
                re.lastIndex = end;
            }
            out.push({ start: m.index, end, tag: m[1], name: attrs.name.value, nameAttr: attrs.name, groupsAttr: attrs.groups || null, attrs: Object.keys(attrs), body });
        }
        return out;
    }

    /** routingOnly is whether an <input> tag only routes: name= and groups=, no body. */
    function routingOnly(tag) {
        return tag.attrs.every(k => k === 'name' || k === 'groups') && tag.body.trim() === '';
    }

    /** splitList is a comma-separated list's names, trimmed, empty ones dropped. */
    function splitList(v) {
        return String(v).split(',').map(x => x.trim()).filter(x => x !== '');
    }

    /**
     * retargetTemplate points the template at the merged input: every
     * input= that named one of from names to (retargetTemplateInputs), and
     * the <input name="…"> tags of from go to to:
     *   - with no tag named to, the first tag of from is renamed to;
     *   - another tag of from merges into the kept one when both only
     *     route (routingOnly): the kept tag's groups= becomes both lists
     *     (no groups= on either, which routes to every group, gives none)
     *     and the other tag goes, with its line.
     * Tags that do more (a body, load=, url=, …) can't be merged safely:
     * the template comes back unchanged with error saying so, and the
     * caller doesn't merge. Returns {template, error}.
     */
    function retargetTemplate(template, from, to) {
        const t = String(template || '');
        const gone = new Set(from || []);
        const tags = inputTags(t);
        const moving = tags.filter(g => gone.has(g.name));
        let kept = tags.find(g => g.name === to) || null;
        const edits = []; // {start, end, text}, applied last first
        let rest = moving;
        if (!kept && moving.length > 0) {
            kept = moving[0];
            rest = moving.slice(1);
            const a = kept.nameAttr;
            edits.push({ start: a.start, end: a.end, text: ` name=${a.quote}${to}${a.quote}` });
        }
        if (rest.length > 0) {
            const bad = [kept, ...rest].find(g => !routingOnly(g));
            if (bad) {
                const list = [kept, ...rest].map(g => `<input name="${g.name}">`);
                return {
                    template: t,
                    error: `The template's ${list.slice(0, -1).join(', ')} and ${list[list.length - 1]} tags do more than route to groups; merge them by hand, then merge the inputs`,
                };
            }
            let groups = kept.groupsAttr ? splitList(kept.groupsAttr.value) : null;
            for (const g of rest) {
                if (!g.groupsAttr || groups === null) {
                    groups = null;
                } else {
                    for (const n of splitList(g.groupsAttr.value)) {
                        if (!groups.includes(n)) {
                            groups.push(n);
                        }
                    }
                }
                // The tag goes, with its line when it is alone on it.
                let start = g.start;
                let end = g.end;
                const lineStart = t.lastIndexOf('\n', start - 1) + 1;
                if (/^[ \t]*$/.test(t.slice(lineStart, start)) && (end === t.length || t[end] === '\n')) {
                    start = lineStart;
                    end = end === t.length ? end : end + 1;
                }
                edits.push({ start, end, text: '' });
            }
            const ga = kept.groupsAttr;
            if (ga && groups === null) {
                edits.push({ start: ga.start, end: ga.end, text: '' });
            } else if (ga) {
                edits.push({ start: ga.start, end: ga.end, text: ` groups=${ga.quote}${groups.join(',')}${ga.quote}` });
            }
        }
        edits.sort((x, y) => y.start - x.start);
        let out = t;
        for (const e of edits) {
            out = out.slice(0, e.start) + e.text + out.slice(e.end);
        }
        return { template: retargetTemplateInputs(out, from, to), error: null };
    }

    const api = {
        outputLabel,
        problemChip,
        textKey,
        commandKey,
        sameCommandGroups,
        groupKey,
        mergeInputs,
        retargetTemplateInputs,
        retargetTemplate,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorInputHints = api;
    }
})(typeof window !== 'undefined' ? window : this);
