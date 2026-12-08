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
 *   command, and sameCommandHintText is the hint about them: captures of
 *   one command belong together as samples of one input (#585), which the
 *   hint offers to move them into (app.js moveIntoSamples, with Undo).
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
     * multi-input parser's declared inputs). sample (#585) is the shown
     * input's shown sample, {name, index, count}, when it has several: the
     * label then names it ("Input a, sample s2 (2 of 3) → …"), and shows
     * even with one input.
     */
    function outputLabel(names, active, commands, order, sample) {
        const list = Array.isArray(names) ? names : [];
        const i = list.indexOf(active);
        // sample (#585): {name, index, count} of the shown input's shown
        // sample, when the input has several; the output is that sample's.
        const several = !!(sample && sample.count > 1 && sample.name);
        if ((list.length < 2 && !several) || i < 0) {
            return null;
        }
        const cmd = commands && has(commands, active) && commands[active] ? String(commands[active]) : '';
        const head = `Input ${active}${cmd && cmd !== active ? ` (${cmd})` : ''}${several ? `, sample ${sample.name} (${sample.index + 1} of ${sample.count})` : ''}`;
        if (list.length < 2) {
            return { text: head, index: i, item: null, total: null };
        }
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
     * inputs and no input of several samples (sampleCounts: {input: how
     * many samples}, #585):
     *   {kind: 'input', input, sample?, index, text, title}: the problem
     *     is on one of names (index 0-based), at p.line when it has one;
     *     on an input with several samples, on p.sample, and the chip
     *     reads input/sample;
     *   {kind: 'template', text: 'template', title}: about the template
     *     itself;
     *   {kind: 'output', text: 'output', title}: a difference from the
     *     approved output (it has a JSON Pointer, no input).
     * A problem naming an input that isn't one of names (a library
     * single-command parser's sample, a multi-input parser's sample set)
     * is treated as having none.
     */
    function problemChip(p, names, sampleCounts) {
        const list = Array.isArray(names) ? names : [];
        const counts = sampleCounts && typeof sampleCounts === 'object' ? sampleCounts : {};
        // With one input, chips still tell its samples apart (#585).
        const severalSamples = list.some(n => has(counts, n) && counts[n] > 1);
        if ((list.length < 2 && !severalSamples) || !p) {
            return null;
        }
        const i = p.input ? list.indexOf(p.input) : -1;
        if (i >= 0) {
            const sample = p.sample && has(counts, p.input) && counts[p.input] > 1 ? p.sample : '';
            const text = sample ? `${p.input}/${sample}` : p.input;
            const chip = {
                kind: 'input', input: p.input, index: i, text,
                title: `Input ${i + 1}: ${p.input}${sample ? `, sample ${sample}` : ''}. Open it${p.line ? ` at line ${p.line}` : ''}`,
            };
            if (sample) {
                chip.sample = sample;
            }
            return chip;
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

    /**
     * A session-setup command a scripted capture often types before the
     * real one ("terminal length 0", "enable", "set cli screen-length 0"):
     * it says nothing about which command the capture is of, so textKey
     * skips it and reads the next prompt line.
     */
    const SETUP_COMMAND = /^(?:en(?:a(?:b(?:le?)?)?)?|term(?:inal)?\s+(?:len(?:gth)?|width|pager|exec|mon(?:itor)?|no)\b.*|set\s+cli\b.*|screen-length\b.*|no\s+page|terminal\s+datadump)\s*$/i;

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
                if (SETUP_COMMAND.test(cmd.trim())) {
                    continue;
                }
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

    /** listNames is "a and b", "a, b and c". */
    function listNames(names) {
        const n = Array.isArray(names) ? names : [];
        return n.length <= 2 ? n.join(' and ') : `${n.slice(0, -1).join(', ')} and ${n[n.length - 1]}`;
    }

    /**
     * sameCommandHintText is the hint shown for a same-command group: the
     * inputs look like captures of one command; inputs are for different
     * commands or sources, and captures of one command belong together as
     * samples of one input (#585), each parsed on its own. The hint offers
     * the move (app.js moveIntoSamples) and Dismiss.
     */
    function sameCommandHintText(group) {
        return `${listNames(group)} look like captures of the same command. Inputs are for different commands or sources; captures of one command belong together as samples of one input, each parsed on its own.`;
    }

    /**
     * sampleMoveText is the hint's text right after a move into samples:
     * what moved, under which sample names (moved: [{from, sample, name}],
     * EditorSamples.moveIntoSamples), and that Undo puts it back.
     */
    function sampleMoveText(group, moved) {
        const g = Array.isArray(group) ? group : [];
        const list = (Array.isArray(moved) ? moved : []).map(m => (m.name === m.from ? m.name : `${m.from} as ${m.name}`));
        return `Moved ${listNames(g.slice(1))} into ${g[0]} as samples (${list.join(', ')}), each capture's text unchanged. Undo puts them back as separate inputs.`;
    }

    /**
     * sampleRestoreText is the bar offering back samples an older page
     * left out (#585 review S1): which inputs, how many samples each, and
     * what Restore will do with each (targets: EditorSamples.offerTargets,
     * worked out against the inputs as they are now): add them to the
     * input they came from, which keeps its current samples and shown
     * text, or bring them back as a new input under the name given (the
     * input was renamed or deleted there). heavy: when they are over the
     * storage budget, how many characters are waiting to be answered.
     */
    function sampleRestoreText(offers, targets, heavy) {
        const list = Array.isArray(offers) ? offers : [];
        const ts = Array.isArray(targets) ? targets : [];
        const what = list.map(o => `${o.from} (${o.samples.length} samples)`);
        const merged = ts.filter(t => t.merge).map(t => t.into);
        const fresh = ts.filter(t => !t.merge);
        const notes = [];
        if (merged.length) {
            notes.push(` Restore adds them to ${listNames(merged)}, which keep${merged.length === 1 ? 's' : ''} ${merged.length === 1 ? 'its' : 'their'} current samples and shown text.`);
        }
        for (const t of fresh) {
            notes.push(` ${t.from} was renamed or deleted there: ${t.into === t.from ? 'they come back as a new input of that name' : `they come back as a new input, ${t.into}, since ${t.from} is now another input`}.`);
        }
        if (heavy) {
            // heavy: how many characters wait (a number), or true.
            const n = typeof heavy === 'number' ? ` (${heavy.toLocaleString('en-US')} characters waiting)` : '';
            notes.push(` They take a lot of this browser's storage${n}: answer this to free it.`);
        }
        return `The samples of ${listNames(what)} were left out when an older version of the editor saved the scratch pad; this page kept a copy.${notes.join('')} Restore them?`;
    }

    const api = {
        sampleRestoreText,
        outputLabel,
        problemChip,
        textKey,
        commandKey,
        sameCommandGroups,
        groupKey,
        listNames,
        sameCommandHintText,
        sampleMoveText,
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.EditorInputHints = api;
    }
})(typeof window !== 'undefined' ? window : this);
