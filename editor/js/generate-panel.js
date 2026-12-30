/**
 * The Generate panel (✨ on the rail): proposes a TTP template for the
 * scratch pad's inputs or the open parser's samples, checks every candidate
 * through the engine, loads the best into Template, lists its gate 1
 * failures, refines it with the model, binds an inferred schema (gate 2),
 * and in library mode saves it as a generated, unapproved parser.
 *
 * - The heuristic always runs, through GenerateCore.heuristicCandidate:
 *   the key=value readings of #984 only where they change no gate 1
 *   verdict on the samples, else generate-core/60's template.
 * - The model is opt-in, from one of two sources: in this browser
 *   (Qwen2.5-Coder-3B through WebLLM, js/generate-webllm.js; nothing
 *   downloads until the person clicks Download), or a model server the
 *   person runs, through its OpenAI-compatible API (Ollama, LM Studio,
 *   llama.cpp, vLLM: js/generate-openai.js, #608). Once loaded it adds a
 *   model candidate, and a hybrid candidate (the model refining the
 *   heuristic's draft with its gate 1 failures) only when the heuristic's
 *   draft fails gate 1.
 * - Every verdict is the engine's (GenerateCore.checkCandidate); nothing
 *   here re-implements a gate.
 * - With WebLLM nothing leaves the browser: the only network fetch is the
 *   model download the person asks for. A model server gets the prompt
 *   (samples included); one on another machine (not loopback) gets it
 *   only after the sample guard passes the samples (offMachineCheck).
 *
 * The pure pipeline at the top (generateCandidates, refineCandidate,
 * fitPrompt, cutReferenceDoc, saveState, ...) takes the engine and the
 * ModelRunner as arguments and is tested by
 * editor/test/generate-panel.test.js with a fake runner and the real
 * engine. The GeneratePanel DOM class is checked in a browser.
 *
 * Loaded as a plain script in the editor (window.EditorGenerate) and as a
 * CommonJS module by the tests.
 */
(function (root) {
    'use strict';

    const node = typeof module !== 'undefined' && module.exports;
    const GC = node ? require('./generate-core.js') : root.GenerateCore;
    const Samples = node ? require('./samples.js') : root.EditorSamples;

    /**
     * The one model offered (#46 measured it). contextTokens is the context
     * window the panel asks WebLLM for (#607): web-llm 0.2.89's model record
     * for this id sets overrides.context_window_size to 4096, and
     * CreateMLCEngine's chatOpts override it (applied over the record's
     * overrides). Qwen2.5-Coder-3B supports 32K; 8192 costs about 36 KB of
     * KV cache a token (36 layers × 2 KV heads × 128 dims × K and V × f16),
     * about 300 MB for the whole cache (kvCacheText), about 150 MB more
     * than at 4096. When it runs out of GPU memory, the runner loads with
     * fallbackContextTokens, the record's own 4096; a runner that reports no
     * window is taken to have that one too. A model-only reply's budget is
     * largeReplyTokens in a window of contextTokens or more, else
     * replyTokens; replyTokens is also the least a draft-rewriting reply
     * gets (replyTokensFor).
     */
    const MODEL = {
        id: 'Qwen2.5-Coder-3B-Instruct-q4f16_1-MLC',
        label: 'Qwen2.5-Coder-3B',
        sizeText: 'about 1.75 GB',
        bytes: 1.75e9,
        contextTokens: 8192,
        fallbackContextTokens: 4096,
        kvCacheText: 'about 300 MB',
        replyTokens: 1024,
        largeReplyTokens: 2048,
    };

    /**
     * LOCAL sizes a model server's reply budget (#636). WebLLM's stays
     * MODEL's. A model-only run on a server gets the room its window leaves
     * after the smallest prompt, never below MODEL's numbers
     * (modelReplyTokens) and at most replyCeilingTokens or windowShare of
     * the window; with "Let the model think" on, a thinking allowance of up
     * to thinkingTokens (and windowShare) more, from what the window still
     * has left (localBudget). windowShare keeps the prompt its samples and
     * doc in a small window: without it an 8K window's reply would take all
     * but the smallest prompt shape. So 4K and 8K windows keep 1024 and
     * 2048, 32K gets 8192, and from 64K up the ceiling.
     */
    const LOCAL = {
        replyCeilingTokens: 16384,
        thinkingTokens: 16384,
        windowShare: 0.25,
    };

    /** Characters per token for text other than digits, a deliberately low guess (CLI output and code tokenize densely). */
    const CHARS_PER_TOKEN = 3;

    /**
     * multiInputNote is what the panel says on a multi-input parser
     * (#477): Generate makes single-input templates only (multi-input
     * generation waits for #37), so Generate, Refine and Save are off;
     * Infer schema still works on it.
     */
    function multiInputNote(path) {
        return `${path} is a multi-input parser: Generate makes templates for single-command parsers only (multi-input generation waits for #37), so it is off here. Infer schema below still works on it, and library mode's Save parser saves the schema it binds.`;
    }
    /** Tokens kept free for the chat template's own tokens and the guess's error. */
    const PROMPT_MARGIN_TOKENS = 160;

    /**
     * ESTIMATE_MARGIN_SHARE is the margin's share of the context window when
     * the prompt is fitted by the estimate, with no tokenizer to count it (a
     * model server without one: Ollama, LM Studio, #608): the estimate can
     * be wrong, and a server may trim a prompt over its window without
     * saying so. The margin is then max(PROMPT_MARGIN_TOKENS, this share).
     */
    const ESTIMATE_MARGIN_SHARE = 0.15;

    /** estimateMargin is the margin for a prompt fitted by the estimate in a window of contextTokens. */
    function estimateMargin(contextTokens) {
        return Math.max(PROMPT_MARGIN_TOKENS, Math.ceil(contextTokens * ESTIMATE_MARGIN_SHARE));
    }

    /**
     * estimateTokens guesses a text's token count when the model's own
     * tokenizer isn't to hand. Calibrated against Qwen2.5's tokenizer (the
     * models offered, #604, #608) on the editor's fixtures and generated
     * route, MAC and IPv6 tables: real / estimate was at most 1.02 on
     * data lines (route tables, colon and dotted MACs, IPv6, the show ip
     * route captures) and about 0.65 on prose, an overcount, the safe side.
     * The rules, per run of non-space characters:
     * - each digit is a token (Qwen2.5 splits numbers into single digits);
     * - each punctuation character is a token (. : / [ ] , - …), except a
     *   repeat of the one before it (a ---- or ==== rule), at 1/8;
     * - each hex letter (a-f) in an address-like run (only hex digits and
     *   . : / [ ] ,, with a . or :, as MACs, IPv6 and hex addresses are) is a
     *   token: there Qwen2.5 splits them one by one, where the old guess of
     *   three characters a token undercounted MAC and IPv6 lines by 25-34%;
     * - any other letter is 1/CHARS_PER_TOKEN of a token;
     * and a run of whitespace is 0.2 of a token alone (it joins the next
     * word), else 1 + 1/16 for each character after the first.
     */
    function estimateTokens(text) {
        const t = String(text || '');
        let n = 0;
        for (const run of t.split(/(\s+)/)) {
            if (!run) continue;
            if (/^\s/.test(run)) {
                n += run.length === 1 ? 0.2 : 1 + (run.length - 1) / 16;
                continue;
            }
            const hexy = /[:.]/.test(run) && /[a-f]/i.test(run) && /^[0-9a-f:.\/\[\],]+$/i.test(run);
            let prev = '';
            for (const ch of run) {
                if (ch >= '0' && ch <= '9') {
                    n += 1;
                } else if (/[A-Za-z]/.test(ch)) {
                    n += hexy && /[a-f]/i.test(ch) ? 1 : 1 / CHARS_PER_TOKEN;
                } else {
                    n += ch === prev ? 1 / 8 : 1;
                }
                prev = ch;
            }
        }
        return n <= 0 ? 0 : Math.ceil(n - 1e-9);
    }

    /** Tokens counted for each message's chat framing (role and turn markers). */
    const MESSAGE_FRAMING_TOKENS = 8;

    /** messagesTokens guesses a chat's token count (each message's text plus its framing). */
    function messagesTokens(messages) {
        return (messages || []).reduce((n, m) => n + estimateTokens(m.content) + MESSAGE_FRAMING_TOKENS, 0);
    }

    /**
     * cutReferenceDoc cuts a reference doc to at most maxChars characters,
     * at a line end when one is in the last fifth, and says whether it cut.
     * @returns {{text: string, cut: boolean}}
     */
    function cutReferenceDoc(doc, maxChars) {
        const text = String(doc || '');
        const max = Math.max(0, Math.floor(maxChars));
        if (text.length <= max) {
            return { text, cut: false };
        }
        let out = text.slice(0, max);
        const nl = out.lastIndexOf('\n');
        if (nl >= max * 0.8) {
            out = out.slice(0, nl);
        }
        return { text: out.replace(/\s+$/, ''), cut: true };
    }

    // The prompt shapes tried, largest first, until the samples and
    // instructions fit the context window with the reply.
    const SHAPES = [
        { maxSamples: 3, maxLines: 40 },
        { maxSamples: 2, maxLines: 40 },
        { maxSamples: 1, maxLines: 40 },
        { maxSamples: 1, maxLines: 25 },
        { maxSamples: 1, maxLines: 15 },
    ];

    /**
     * A context window at least this big (a model on a server, #608) is
     * offered BIG_SHAPES first: every sample with all its lines, then every
     * sample cut to 200 lines, then up to six cut to 80. The reference doc
     * goes after, in what is left, as always.
     */
    const BIG_CONTEXT_TOKENS = 16384;
    const BIG_SHAPES = [
        { maxSamples: Infinity, maxLines: Infinity },
        { maxSamples: Infinity, maxLines: 200 },
        { maxSamples: 6, maxLines: 80 },
    ];

    /** shapesFor is the prompt shapes for a context window, largest first. */
    function shapesFor(contextTokens) {
        return contextTokens >= BIG_CONTEXT_TOKENS ? BIG_SHAPES.concat(SHAPES) : SHAPES;
    }

    const promptChars = messages => messages.reduce((n, m) => n + String(m.content).length, 0);

    /**
     * fitSteps is fitPrompt's logic as a generator: it yields each prompt it
     * considers and is sent back that prompt's token count, so the same
     * steps run on the estimate (fitPrompt) or on the model's tokenizer
     * (fitPromptCounted). It returns fitPrompt's result, or null when
     * opts.shorterThan leaves no prompt shape to try.
     */
    function* fitSteps(samples, opts) {
        const contextTokens = opts.contextTokens || MODEL.contextTokens;
        const reply = opts.replyTokens || MODEL.replyTokens;
        const margin = opts.marginTokens || PROMPT_MARGIN_TOKENS;
        const budget = contextTokens - reply - margin;
        const base = { command: opts.command, draft: opts.draft, previous: opts.previous };
        // The shapes to try: all of them, or (a retry) only those whose
        // prompt, before any doc, is shorter than the one that was cut off;
        // opts.smallest: only the smallest shape (localBudget's room).
        const shapes = [];
        const all = shapesFor(contextTokens);
        for (const s of opts.smallest ? all.slice(-1) : all) {
            const messages = GC.buildMessages(samples, Object.assign({}, base, s));
            const chars = promptChars(messages);
            if (opts.shorterThan === undefined || chars < opts.shorterThan) {
                shapes.push({ shape: s, messages, chars });
            }
        }
        if (shapes.length === 0) {
            return null;
        }
        let pick = shapes[shapes.length - 1];
        let tokens = 0;
        for (const s of shapes) {
            pick = s;
            tokens = yield s.messages;
            if (tokens <= budget) {
                break;
            }
        }
        const shape = pick.shape;
        let messages = pick.messages;
        const doc = { given: !!(opts.referenceDoc && String(opts.referenceDoc).trim()), used: false, cut: false, chars: 0 };
        if (doc.given) {
            // What the doc's own framing costs: the heading and its fence.
            const framing = estimateTokens('Vendor documentation for this command (excerpt):\n```\n\n```\n') + 4;
            const room = budget - tokens - framing;
            let maxChars = room * CHARS_PER_TOKEN;
            // The cut is a guess from the tokens left; the whole prompt is
            // counted again, and while it overflows the doc is cut to the
            // share of its characters that its tokens left room for.
            for (let tries = 0; maxChars >= 200 && tries < 6; tries++) {
                const c = cutReferenceDoc(opts.referenceDoc, maxChars);
                const text = c.cut ? c.text + '\n... (cut to fit the model\'s context window)' : c.text;
                const withDoc = GC.buildMessages(samples, Object.assign({}, base, shape, { referenceDoc: text, maxDocChars: Infinity }));
                const n = yield withDoc;
                if (n <= budget) {
                    messages = withDoc;
                    tokens = n;
                    Object.assign(doc, { used: true, cut: c.cut, chars: c.text.length });
                    break;
                }
                const docTokens = Math.max(1, n - tokens);
                const shorter = Math.floor(c.text.length * Math.max(0, room) / docTokens * 0.95);
                maxChars = Math.min(shorter, Math.floor(Math.min(c.text.length, maxChars) * 0.9));
            }
        }
        return {
            messages, doc, maxSamples: shape.maxSamples, maxLines: shape.maxLines, tokens, budget,
            promptChars: pick.chars, reply, contextTokens, margin, fits: tokens <= budget,
        };
    }

    /**
     * fitPrompt builds a model prompt (GenerateCore.buildMessages) that fits
     * the model's context window, by the estimate (estimateTokens): the
     * instructions and samples first (as many samples and lines as fit),
     * then the reference doc cut to the tokens left, never a flat character
     * count. opts: {command, referenceDoc (text), draft, previous,
     * contextTokens, replyTokens, shorterThan (a retry: only prompts, before
     * the doc, shorter than this many characters), marginTokens (default
     * PROMPT_MARGIN_TOKENS)}. budget is what the prompt may take:
     * contextTokens - reply - margin; fits
     * says whether it does (when even the smallest shape is over, it is
     * still returned, with fits false).
     * @returns {{messages, doc: {given, used, cut, chars}, maxSamples, maxLines, tokens, budget, promptChars, reply, contextTokens, margin, fits}|null}
     *   null only when shorterThan leaves no shape.
     */
    function fitPrompt(samples, opts = {}) {
        const it = fitSteps(samples, opts);
        let r = it.next();
        while (!r.done) {
            r = it.next(messagesTokens(r.value));
        }
        return r.value;
    }

    /**
     * fitPromptCounted is fitPrompt with every prompt counted by
     * countTokens (the loaded model's tokenizer, ModelRunner.countTokens),
     * plus each message's framing. tokens is then the tokenizer's count.
     */
    async function fitPromptCounted(samples, opts, countTokens) {
        const memo = new Map();
        const count = async text => {
            if (!memo.has(text)) {
                const n = await countTokens(text);
                if (typeof n !== 'number' || !Number.isFinite(n)) {
                    throw new Error('the tokenizer gave no count');
                }
                memo.set(text, n);
            }
            return memo.get(text);
        };
        const it = fitSteps(samples, opts);
        let r = it.next();
        while (!r.done) {
            let n = 0;
            for (const m of r.value) {
                n += (await count(String(m.content))) + MESSAGE_FRAMING_TOKENS;
            }
            r = it.next(n);
        }
        if (r.value) r.value.counted = true;
        return r.value;
    }

    /**
     * fitFor fits the prompt for a runner: by its own tokenizer when it has
     * one (countTokens), else (or if counting fails) by the estimate.
     */
    async function fitFor(runner, samples, opts) {
        if (runner && typeof runner.countTokens === 'function') {
            try {
                return await fitPromptCounted(samples, opts, t => runner.countTokens(t));
            } catch (err) {
                // The estimate still gives a prompt.
            }
        }
        // No tokenizer: the estimate, with a wider margin for its error (#608).
        const contextTokens = opts.contextTokens || MODEL.contextTokens;
        return fitPrompt(samples, runner ? Object.assign({}, opts, { marginTokens: estimateMargin(contextTokens) }) : opts);
    }

    /**
     * trimWarning compares the prompt tokens the server says it read
     * (usage.prompt_tokens) with what was sent (fit.tokens), and warns when
     * it read noticeably fewer: a sign it cut the prompt to a smaller window
     * than it reported (#608). "Noticeably" is under 90% of a tokenizer's
     * count, or under 60% of the estimate; prompts under 512 tokens aren't
     * judged. Why 60%: the old estimate (three characters a token past the
     * digits) undercounted Qwen2.5 by 25-28% on route and MAC/IPv6 lines,
     * so an untrimmed prompt could read up to 1.28 of it and a trim could
     * hide in that. Since #608's round 3 estimateTokens counts punctuation
     * and address hex letters as Qwen2.5 does, and measured: real / estimate
     * at most 1.02 on data lines, 0.86-0.96 on whole prompts fitted at 16K
     * and 32K (route, MAC and IPv6 captures), and down to about 0.66 on pure
     * prose (the instructions, overcounted on purpose). So an untrimmed
     * prompt reads about 0.66-1.02 of the estimate, and 60% sits below that
     * spread: the estimate's error doesn't fire it; a prompt cut to well
     * under what was fitted (a server window half the size, or less) does.
     * A smaller cut can go unflagged, which is why Ollama's requests also
     * name their window (num_ctx) and refuse an over-long prompt.
     */
    function trimWarning(fit, finish) {
        const used = finish && finish.usage && finish.usage.prompt_tokens;
        if (typeof used !== 'number' || !Number.isFinite(used) || !fit || fit.tokens < 512) return '';
        const share = fit.counted ? 0.9 : 0.6;
        if (used >= fit.tokens * share) return '';
        return `the server may have trimmed the prompt: it read ${used} tokens of a prompt ${fit.counted ? 'counted' : 'estimated'} at ${fit.tokens}`;
    }

    /**
     * hasUnclosedGroup reports whether a template opens more <group> tags
     * than it closes: the mark of a reply cut off mid-template.
     */
    function hasUnclosedGroup(template) {
        const t = String(template || '');
        const opens = (t.match(/<group(?=[\s>])[^>]*>/g) || []).filter(tag => !/\/>$/.test(tag)).length;
        const closes = (t.match(/<\/group\s*>/g) || []).length;
        return opens > closes;
    }

    /** CUT_OFF begins what a candidate whose reply was cut off says; the rest says why. */
    const CUT_OFF = 'the model\'s reply was cut off before the template ended';

    /** How much a draft-rewriting reply's budget gets per draft token, plus DRAFT_REPLY_EXTRA. */
    const DRAFT_REPLY_FACTOR = 1.5;
    const DRAFT_REPLY_EXTRA = 128;

    /**
     * draftTokens counts a draft's tokens by the runner's tokenizer when it
     * has one (countTokens), else (or if counting fails) by the estimate.
     */
    async function draftTokens(runner, text) {
        if (runner && typeof runner.countTokens === 'function') {
            try {
                const n = await runner.countTokens(text);
                if (typeof n === 'number' && Number.isFinite(n)) return n;
            } catch (err) {
                // The estimate below.
            }
        }
        return estimateTokens(text);
    }

    /**
     * modelReplyTokens is a model-only run's reply budget in a context window
     * of contextTokens: MODEL.largeReplyTokens from MODEL.contextTokens up
     * (a route table's template needs it), else MODEL.replyTokens.
     */
    function modelReplyTokens(contextTokens) {
        return contextTokens >= MODEL.contextTokens ? MODEL.largeReplyTokens : MODEL.replyTokens;
    }

    /** isLocalRunner says whether a runner is a model server's (generate-openai.js), whose reply budget scales with its window (#636). */
    function isLocalRunner(runner) {
        return !!runner && runner.source === 'server';
    }

    /**
     * localBudget sizes a model server's budget from the room its window of
     * contextTokens leaves after the smallest prompt (smallestTokens, with
     * margin): reply is that room, never below modelReplyTokens and at most
     * LOCAL.replyCeilingTokens or LOCAL.windowShare of the window (or need,
     * a draft's, when that is more); think, with thinking on, is what the
     * room still has after the reply, at most LOCAL.thinkingTokens and
     * LOCAL.windowShare of the window.
     * byDraft says the draft's need set reply.
     * @returns {{reply: number, think: number, room: number, byDraft: boolean}}
     */
    function localBudget(contextTokens, smallestTokens, margin, thinking, need) {
        const room = contextTokens - margin - smallestTokens;
        const share = Math.floor(contextTokens * LOCAL.windowShare);
        const scaled = Math.max(modelReplyTokens(contextTokens), Math.min(LOCAL.replyCeilingTokens, share, room));
        const byDraft = (need || 0) > scaled;
        const reply = byDraft ? need : scaled;
        const think = thinking ? Math.max(0, Math.min(LOCAL.thinkingTokens, share, room - reply)) : 0;
        return { reply, think, room, byDraft };
    }

    /**
     * replyBudget is a run's reply budget (#607), and whether a draft raised
     * it. A model-only run gets opts.replyTokens, else modelReplyTokens of
     * opts.contextTokens (else the runner's window). A run that rewrites a
     * template (opts.previous.template: a hybrid's heuristic draft, or a
     * refined candidate) must have room to write it out again: the draft's
     * tokens as the prompt shows it (less its <doc>, GenerateCore.stripDoc,
     * as buildMessages puts it there) × DRAFT_REPLY_FACTOR +
     * DRAFT_REPLY_EXTRA, never under opts.replyTokens (default
     * MODEL.replyTokens).
     *
     * A model server's run (isLocalRunner) with samples and no
     * opts.replyTokens is sized by localBudget instead (#636): the room its
     * window leaves after the smallest prompt for those samples, capped at
     * LOCAL.replyCeilingTokens, a draft's need still its floor; and think,
     * the thinking allowance on top when the runner's thinking is on.
     * @returns {Promise<{reply: number, byDraft: boolean, think: number}>}
     */
    async function replyBudget(runner, opts, samples) {
        const draft = opts.previous && opts.previous.template;
        const shown = draft ? GC.stripDoc(String(draft)) : '';
        if (isLocalRunner(runner) && samples && !opts.replyTokens) {
            const contextTokens = opts.contextTokens || runnerContextTokens(runner);
            const small = await fitFor(runner, samples, { command: opts.command, draft: opts.draft, previous: opts.previous, contextTokens, replyTokens: 1, smallest: true });
            const need = shown.trim() ? Math.ceil((await draftTokens(runner, shown)) * DRAFT_REPLY_FACTOR) + DRAFT_REPLY_EXTRA : 0;
            const b = localBudget(contextTokens, small.tokens, small.margin, runner.thinking === true, need);
            return { reply: b.reply, byDraft: b.byDraft, think: b.think };
        }
        if (!shown.trim()) {
            return { reply: opts.replyTokens || modelReplyTokens(opts.contextTokens || runnerContextTokens(runner)), byDraft: false, think: 0 };
        }
        const floor = opts.replyTokens || MODEL.replyTokens;
        const need = Math.ceil((await draftTokens(runner, shown)) * DRAFT_REPLY_FACTOR) + DRAFT_REPLY_EXTRA;
        return need > floor ? { reply: need, byDraft: true, think: 0 } : { reply: floor, byDraft: false, think: 0 };
    }

    /** replyTokensFor is replyBudget's reply budget alone (samples: a model server's, to size it by its window). */
    async function replyTokensFor(runner, opts, samples) {
        return (await replyBudget(runner, opts, samples)).reply;
    }

    /**
     * runnerContextTokens is the context window prompts are fitted to: a
     * runner's own (ModelRunner.contextTokens); MODEL.fallbackContextTokens
     * (4096, the safe guess) for a runner that reports none; with no runner
     * at all, MODEL.contextTokens, the window the panel's model asks for.
     */
    function runnerContextTokens(runner) {
        if (!runner) return MODEL.contextTokens;
        const n = runner.contextTokens;
        return typeof n === 'number' && n > 0 ? n : MODEL.fallbackContextTokens;
    }

    /** noRoom says that no prompt fits the context window with fit's reply budget; byDraft, that the draft set that budget; think, the thinking allowance in fit.reply. */
    function noRoom(fit, byDraft, think) {
        return `no prompt fits the model's ${fit.contextTokens}-token context window with room for a ${fit.reply - (think || 0)}-token reply` +
            (byDraft ? ' (the draft it rewrites needs that much)' : '') + (think ? ` and ${think} tokens for thinking` : '') + `: the smallest prompt is ${fit.tokens} tokens.`;
    }

    /**
     * thinkingLine is what the connected line says about thinking (#636):
     * whether the panel asks for it off or lets the model think, and, when
     * the server refused the switch (chat_template_kwargs or think dropped
     * for the connection), that the model may think whatever the box says.
     */
    function thinkingLine(r) {
        const dropped = (r && Array.isArray(r.droppedFields) ? r.droppedFields : []).filter(f => f === 'chat_template_kwargs' || f === 'think');
        if (dropped.length) {
            return `The server refused the thinking switch (${dropped.join(', ')}), so the model may think whatever "Let the model think" says.`;
        }
        return r && r.thinking ? 'The model may think first (Let the model think is on).' : 'The panel asks the server to turn the model\'s thinking off.';
    }

    /** thinkChars is the length of the thinking in a reply's own text (a <think> block, closed or not), 0 when none. */
    function thinkChars(raw) {
        const m = /<think>([\s\S]*?)(<\/think>|$)/.exec(String(raw || ''));
        return m ? m[1].trim().length : 0;
    }

    /** replyThinking is how many tokens a reply spent thinking, by the runner's report or its own <think> text: {tokens, exact}, or null. */
    function replyThinking(raw, finish) {
        const n = finish && finish.reasoningTokens;
        if (typeof n === 'number' && Number.isFinite(n) && n > 0) return { tokens: n, exact: true };
        const c = Math.max((finish && typeof finish.reasoningChars === 'number' && finish.reasoningChars) || 0, thinkChars(raw));
        return c > 0 ? { tokens: Math.max(1, Math.round(c / CHARS_PER_TOKEN)), exact: false } : null;
    }

    /**
     * emptyReplyText says why a reply (not cut off) gave no template: it
     * held thinking only, or nothing at all (#636).
     */
    function emptyReplyText(raw, finish) {
        const t = replyThinking(raw, finish);
        if (t) return `the model replied with thinking only (${t.exact ? '' : 'about '}${t.tokens} tokens) and no template.`;
        return 'the model\'s reply was empty.';
    }

    /** offHintFor is offHint for a reply that thought, else ''. */
    function offHintFor(raw, finish, offHint) {
        return replyThinking(raw, finish) ? offHint : '';
    }

    /**
     * budgetText names the budget a cut-off reply reached (#636): the
     * editor's own reply budget (fit.reply less think), the thinking
     * allowance on top when there is one, and the model's context window,
     * so it doesn't read as a limit of the model.
     */
    function budgetText(fit, think) {
        return `the editor's ${fit.reply - (think || 0)}-token reply budget${think ? ` (plus ${think} tokens for thinking)` : ''} in the model's ${fit.contextTokens}-token context window`;
    }

    /**
     * thinkingText says how much of a reply went on thinking, when the
     * runner reported it (onFinish's reasoningTokens, or reasoningChars
     * when the server gave the thinking's text but no count), else ''.
     */
    function thinkingText(finish) {
        if (!finish) return '';
        const n = finish.reasoningTokens;
        if (typeof n === 'number' && Number.isFinite(n) && n > 0) return ` (${n} tokens of it went on thinking)`;
        const c = finish.reasoningChars;
        if (typeof c === 'number' && Number.isFinite(c) && c > 0) return ` (about ${Math.max(1, Math.round(c / CHARS_PER_TOKEN))} tokens of it, ${c} characters, went on thinking)`;
        return '';
    }

    /** failedCandidate is a candidate the model couldn't produce, ranked last. */
    function failedCandidate(generator, err) {
        return {
            template: '', generator, error: String((err && err.message) || err), gate1: { passed: false, failures: [] }, gate2: null,
            failures: [], warnings: [], samples: [], unmatched: 0, capturedDigitTokens: 0, groups: 0,
        };
    }

    function isAbort(err) {
        return !!err && err.name === 'AbortError';
    }

    let nextId = 1;

    /** withMeta adds the panel's fields to a checked candidate: id, label, the prompt's doc use. */
    function withMeta(c, meta) {
        return Object.assign(c, { id: nextId++, label: meta.label || c.generator, docUsed: !!meta.docUsed, docCut: !!meta.docCut, round: meta.round || 0 });
    }

    /** fallbackText says why a runner loaded with a smaller window than it asked for (ModelRunner.contextFallback), or nothing. */
    function fallbackText(runner) {
        const f = runner && runner.contextFallback;
        return f && f.wanted ? ` (${f.wanted} didn't fit in GPU memory: ${f.reason || 'no reason given'})` : '';
    }

    /** withModel records on a model candidate the model that made it, for its provenance. */
    function withModel(c, runner) {
        if (runner) Object.assign(c, { modelId: runner.modelId, modelVersion: runner.modelVersion });
        return c;
    }

    /** shapeText says what a prompt shape shows: "1 sample, up to 25 lines". */
    function shapeText(fit) {
        const samples = fit.maxSamples === Infinity ? 'every sample' : `${fit.maxSamples} sample${fit.maxSamples === 1 ? '' : 's'}`;
        return fit.maxLines === Infinity ? `${samples}, all of its lines` : `${samples}, up to ${fit.maxLines} lines each`;
    }

    /**
     * candidateLabel names a model candidate after what made it when the
     * runner says ("model (ollama: qwen2.5-coder:32b)"), so a comparison
     * later shows which model wrote which template (#608).
     */
    function candidateLabel(generator, runner, refined) {
        const who = runner && runner.label;
        if (refined) return who ? `${generator} (${who}, refined)` : `${generator} (refined)`;
        return who ? `${generator} (${who})` : generator;
    }

    /**
     * guardFindingsText lists up to three of the guard's findings, masked as
     * the engine masks them: "kind preview (file:line)".
     */
    function guardFindingsText(result) {
        const fs = (result && result.findings) || [];
        const shown = fs.slice(0, 3).map(f => `${f.kind} ${f.preview} (${f.file}${f.line ? `:${f.line}` : ''})`);
        return shown.join('; ') + (fs.length > 3 ? `; and ${fs.length - 3} more` : '');
    }

    /**
     * destination says where a runner sends the prompt: its host, and the
     * server that forwards it there when it does (an Ollama cloud model).
     */
    function destination(runner) {
        const host = (runner && runner.host) || 'another machine';
        if (runner && runner.forwardedTo) {
            let via = '';
            try {
                via = new URL(runner.baseURL).host;
            } catch (e) {
                via = 'the model server';
            }
            return `${host} (the model server at ${via} forwards it there)`;
        }
        return host;
    }

    /** What the sample guard can't catch before a template exists: said wherever samples may leave the machine. */
    const GUARD_LIMITS = 'The sample guard only matches patterns here (addresses, MACs, emails, secret lines): it does not catch host names, usernames, serial numbers or free-text descriptions.';

    /**
     * offMachineConfirmText is the question asked, once per host per
     * session, before anything goes to a model server on another machine
     * (#608): what is about to be sent, and what the guard can't catch.
     * what: {inputs: [sample names], referenceDoc (its name, or ''),
     * template (true when the template in Template is sent: Refine)}.
     */
    function offMachineConfirmText(runner, what) {
        const names = (what && what.inputs) || [];
        const lines = [
            `Send to ${destination(runner)}, off this machine?`,
            '',
            'Each Generate or Refine sends:',
            `- ${names.length === 1 ? 'the sample' : `the ${names.length} samples`}${names.length ? ` (${names.slice(0, 6).join(', ')}${names.length > 6 ? ', …' : ''})` : ''}, and a template draft made from them;`,
            what && what.referenceDoc ? `- the reference doc (${what.referenceDoc});` : '- no reference doc;',
            what && what.template ? '- the template in Template, with its failures and your note.' : '- the template in Template when you Refine.',
            '',
            `The sample guard has passed them. ${GUARD_LIMITS}`,
            '',
            'Send them? (Asked once for this host until the page is reloaded.)',
        ];
        return lines.join('\n');
    }

    /**
     * sendKey is what a yes to offMachineConfirmText is remembered under:
     * the server's scheme, host and port, and the host it forwards to, if
     * any (a yes for one server, or one forwarding, is not a yes for another).
     */
    function sendKey(runner) {
        let origin = (runner && runner.host) || '';
        try {
            origin = new URL(runner.baseURL).origin;
        } catch (e) {
            // A runner without a base URL: its host alone.
        }
        return runner && runner.forwardedTo ? `${origin} → ${runner.forwardedTo}` : origin;
    }

    /** sendKinds lists the kinds of text a run sends: samples always, the reference doc and the template when they go. */
    function sendKinds(what) {
        const kinds = ['samples'];
        if (what && what.referenceDoc) kinds.push('reference doc');
        if (what && what.template) kinds.push('template');
        return kinds;
    }

    /** guardTextFiles are the extra texts a prompt carries, as files the guard scans (outside any parser). */
    const PROMPT_FILES = { referenceDoc: 'generate-prompt/reference-doc.txt', template: 'generate-prompt/template.ttp' };

    /**
     * offMachineCheck runs before anything goes to a model server on
     * another machine (a runner whose leavesMachine is true: its host isn't
     * loopback, or the server forwards the model elsewhere, #608). It passes
     * at once for a runner on this machine. Otherwise:
     * 1. the sample guard (engineGuard, through the engine) scans the
     *    samples and the other texts the prompt carries (opts.referenceDoc,
     *    opts.template), and any finding not accepted blocks: with a
     *    library open (guard: {files, paths}), the parser's files with its
     *    guard.yaml and the library's; in the scratch pad, the inputs;
     * 2. opts.confirm(text, host), when given, is asked (offMachineConfirmText):
     *    a no blocks too. The panel asks once per host per session.
     * @returns {Promise<{passed: boolean, scanned: boolean, declined?: boolean, message: string, result: object|null}>}
     */
    async function offMachineCheck(engine, runner, samples, guard, opts = {}) {
        if (!runner || !runner.leavesMachine) return { passed: true, scanned: false, message: '', result: null };
        const where = destination(runner);
        let g;
        try {
            g = guard ? { files: Object.assign({}, guard.files), paths: (guard.paths || []).slice() } : scratchGuardFiles(samples);
        } catch (err) {
            return { passed: false, scanned: false, result: null, message: `The samples would go to ${where}, off this machine, and the sample guard can't check them: ${err.message}. Nothing was sent.` };
        }
        const enc = typeof TextEncoder === 'function' ? new TextEncoder() : null;
        for (const [key, file] of Object.entries(PROMPT_FILES)) {
            const text = opts[key];
            if (text && String(text).trim()) {
                g.files[file] = enc ? enc.encode(String(text)) : String(text);
                if (g.paths.length) g.paths.push(file);
            }
        }
        const res = await engine.engineGuard(g.files, { paths: g.paths });
        if (res.error || !res.result) {
            return { passed: false, scanned: true, result: null, message: `The samples would go to ${where}, off this machine, and the sample guard couldn't check them first: ${res.error || 'no result'}. Nothing was sent.` };
        }
        const r = res.result;
        if (!r.passed) {
            const n = (r.findings || []).length;
            const probs = (r.problems || []).length;
            const what = [n ? `${n} finding${n === 1 ? '' : 's'} not accepted (${guardFindingsText(r)})` : '', probs ? `${probs} problem${probs === 1 ? '' : 's'} (${r.problems[0].message})` : ''].filter(Boolean).join(' and ');
            const fix = guard ? 'Anonymize the samples or accept the findings (Library → guard), edit the reference doc or template, or use a model server on this machine (localhost).'
                : 'Replace those values in the inputs, the reference doc or the template, or use a model server on this machine (localhost).';
            return { passed: false, scanned: true, result: r, message: `The samples would go to ${where}, off this machine, and the sample guard found ${what}. Nothing was sent. ${fix}` };
        }
        if (opts.confirm) {
            const what = opts.what || { inputs: (samples || []).map(s => s.name), referenceDoc: opts.referenceDoc ? 'pasted' : '', template: !!opts.template };
            const text = offMachineConfirmText(runner, what);
            if (!(await opts.confirm(text, sendKey(runner), sendKinds(what)))) {
                return { passed: false, scanned: true, declined: true, result: r, message: `Nothing was sent to ${where}: you chose not to send the samples off this machine.` };
            }
        }
        return { passed: true, scanned: true, message: '', result: r };
    }

    /** scratchGuardFiles is the scratch pad's samples as files for the guard: samples/<name>.txt. */
    function scratchGuardFiles(samples) {
        const files = {};
        const enc = typeof TextEncoder === 'function' ? new TextEncoder() : null;
        (samples || []).forEach((s, i) => {
            const name = String(s.name || `sample-${i + 1}`).replace(/[^A-Za-z0-9._-]/g, '_') || `sample-${i + 1}`;
            const file = `samples/${name}.txt`;
            if (Object.prototype.hasOwnProperty.call(files, file)) {
                // One would hide the other from the guard.
                throw Object.assign(new Error(`the inputs ${JSON.stringify(s.name)} and another tidy to the same name for the sample guard (${file}): rename one`), { code: 'guard-names' });
            }
            files[file] = enc ? enc.encode(String(s.text || '')) : String(s.text || '');
        });
        return { files, paths: [] };
    }

    /**
     * modelRun asks the runner for a template from a prompt that fits, and
     * checks it. The reply budget is replyTokensFor's (a run rewriting a
     * draft gets room for it, #607), and the prompt is fitted into what the
     * context window has left; when no prompt shape fits, it is a failed
     * candidate that says so, and the model is not asked. A runner failure
     * (other than an abort, which rejects) gives a failed candidate. A reply
     * cut off at its token limit (the runner's finishReason "length") is
     * retried once with double the reply budget and a prompt fitted into
     * what remains; a reply that stops with a <group> never closed is
     * retried once with the next smaller prompt shape, when there is one.
     * Cut off again, it is a failed candidate with no template (#604).
     *
     * The prompt can also be too big for the server, which counts tokens
     * itself (#608): Ollama refuses it (HTTP 400 "…longer than the context
     * length…", promptTooLong), or a reply stops with the window full
     * before its budget (windowFull). Either is retried once with a
     * smaller prompt and the same reply budget; with none smaller left, or
     * again, it fails saying the prompt didn't fit, in the panel's words.
     */
    async function modelRun(engine, source, runner, samples, generator, opts) {
        const step = opts.onStep || (() => {});
        // The window the model loaded with (ModelRunner.contextTokens),
        // unless the caller gives one; MODEL's when the runner doesn't say.
        opts = Object.assign({}, opts, { contextTokens: opts.contextTokens || runnerContextTokens(runner) });
        const budget = await replyBudget(runner, opts, samples);
        // think: the thinking allowance (#636), on top of the reply budget:
        // every fit and request below carries reply + think as its budget.
        const think = budget.think || 0;
        let fit = await fitFor(runner, samples, Object.assign({}, opts, { replyTokens: budget.reply + think }));
        if (!fit.fits) {
            return withModel(withMeta(failedCandidate(generator, noRoom(fit, budget.byDraft, think)), { label: opts.label, round: opts.round }), runner);
        }
        let template;
        let retried = null; // the first reply's budget, once retried for a "length" cut-off; true for an unclosed <group>
        let promptRetried = false; // once retried with a smaller prompt because the server counted it too big
        let lastFinish = null;
        // tooBig retries once with a smaller prompt, the reply budget kept,
        // when the server found the prompt too big for its window; it
        // returns the failed candidate when it can't.
        const tooBig = async (why, said) => {
            const fail = text => withModel(withMeta(failedCandidate(generator, text), { label: opts.label, docUsed: fit.doc.used, docCut: fit.doc.cut, round: opts.round }), runner);
            const what = `the prompt didn't fit the model's ${fit.contextTokens}-token context window (${why})`;
            if (promptRetried) return fail(`${what}, again after a retry with a smaller prompt`);
            const smaller = await fitFor(runner, samples, Object.assign({}, opts, { replyTokens: fit.reply, shorterThan: fit.promptChars }));
            if (!smaller || !smaller.fits) return fail(`${what}, and no smaller prompt is left to retry with`);
            promptRetried = true;
            fit = smaller;
            step(`${said}: retrying with a smaller prompt (${shapeText(fit)})…`);
            return null;
        };
        // offHint: what to do when thinking used the budget up (#636).
        const offHint = runner.thinking === true ? ' Turning off "Let the model think" in the model-server settings leaves the whole budget for the template.' : '';
        for (;;) {
            let finish = null;
            let raw = '';
            try {
                raw = await runner.generate(fit.messages, { signal: opts.signal, maxTokens: fit.reply, onFinish: f => { finish = f; } });
                // The heuristic's notes don't describe a model's template (#581).
                template = GC.stripHeuristicDoc(GC.extractTemplate(raw));
            } catch (err) {
                if (isAbort(err)) {
                    throw err;
                }
                if (promptTooLong(err)) {
                    const out = await tooBig('the server counted more tokens than estimated, and refused it',
                        `The model server refused the ${opts.label || generator} prompt as longer than its ${fit.contextTokens}-token window (it counted more tokens than estimated)`);
                    if (out) return out;
                    continue;
                }
                return withModel(withMeta(failedCandidate(generator, err), { label: opts.label }), runner);
            }
            lastFinish = finish;
            const atLimit = !!(finish && finish.finishReason === 'length');
            if (!atLimit && !template.trim()) {
                // Nothing to check: a reply of thinking alone, or nothing (#636).
                const meta = { label: opts.label, docUsed: fit.doc.used, docCut: fit.doc.cut, round: opts.round };
                return withModel(withMeta(failedCandidate(generator, emptyReplyText(raw, finish) + offHintFor(raw, finish, offHint)), meta), runner);
            }
            if (!atLimit && !hasUnclosedGroup(template)) {
                break;
            }
            const full = atLimit ? windowFull(fit, finish) : null;
            if (full) {
                const out = await tooBig(`it filled the window: the server counted ${full.prompt} prompt tokens, more than estimated, leaving ${full.reply} for the reply`,
                    `The model's ${opts.label || generator} reply filled its ${fit.contextTokens}-token context window before the template ended (the prompt took ${full.prompt} tokens, leaving ${full.reply} of the ${fit.reply}-token reply budget)`);
                if (out) return out;
                continue;
            }
            const failed = why => withModel(withMeta(failedCandidate(generator, CUT_OFF + why), { label: opts.label, docUsed: fit.doc.used, docCut: fit.doc.cut, round: opts.round }), runner);
            // The editor's own budget ran out, not the model's: say so, with
            // the window, what went on thinking, and (thinking on) what to do.
            const thought = thinkingText(finish);
            const hint = atLimit ? offHint : '';
            const limit = `: it reached ${budgetText(fit, think)}`;
            if (retried) {
                return failed(atLimit
                    ? limit + (typeof retried === 'number' ? ` (after a retry that ${fit.reply - think === retried * 2 ? 'doubled' : 'raised'} it from ${retried})` : ' (again after a retry)') + thought + '.' + hint
                    : ': a <group> was never closed (again after a retry).');
            }
            if (atLimit) {
                // The reply, not the prompt, ran out: give it twice the room,
                // or as much as the window has left beside the smallest prompt.
                let larger = await fitFor(runner, samples, Object.assign({}, opts, { replyTokens: (fit.reply - think) * 2 + think }));
                if (!larger.fits) {
                    const room = larger.contextTokens - larger.margin - larger.tokens;
                    if (room > fit.reply) {
                        larger = await fitFor(runner, samples, Object.assign({}, opts, { replyTokens: room }));
                    }
                }
                if (!larger.fits) {
                    return failed(`${limit}${thought}, and a ${larger.reply - think}-token reply budget leaves no room for the prompt in the model's ${larger.contextTokens}-token context window.${hint}`);
                }
                retried = fit.reply - think;
                step(`The model's ${opts.label || generator} reply reached ${budgetText(fit, think)} before the template ended${thought}: retrying with a ${larger.reply - think}-token reply budget (${shapeText(larger)})…`);
                fit = larger;
                continue;
            }
            const smaller = await fitFor(runner, samples, Object.assign({}, opts, { replyTokens: fit.reply, shorterThan: fit.promptChars }));
            if (!smaller || !smaller.fits) {
                return failed(': a <group> was never closed (no smaller prompt to retry with).');
            }
            retried = true;
            fit = smaller;
            step(`The model's ${opts.label || generator} reply ended with a <group> never closed: retrying with a smaller prompt (${shapeText(fit)})…`);
        }
        const c = await GC.checkCandidate(engine, source, template, { generator });
        const trimmed = trimWarning(fit, lastFinish);
        if (trimmed) c.serverWarning = trimmed;
        return withModel(withMeta(c, { label: opts.label, docUsed: fit.doc.used, docCut: fit.doc.cut, round: opts.round }), runner);
    }

    /**
     * promptTooLong reports whether a runner's error is the server refusing
     * a prompt longer than its window (Ollama, with truncate off: HTTP 400
     * "the prompt is longer than the context length currently available…").
     */
    function promptTooLong(err) {
        return !!err && err.code === 'http' && err.status === 400 && /longer than the context length/i.test(String(err.message || ''));
    }

    /**
     * windowFull says whether a reply cut off at "length" stopped because
     * the context window filled, not its own budget: the server's usage
     * shows fewer reply tokens than the budget, with prompt and reply
     * together at the window. It returns {prompt, reply} (the counts), or
     * null when the reply used its budget, or there is no usage to tell.
     */
    function windowFull(fit, finish) {
        const u = finish && finish.usage;
        const p = u && u.prompt_tokens;
        const c = u && u.completion_tokens;
        if (typeof p !== 'number' || typeof c !== 'number' || !Number.isFinite(p) || !Number.isFinite(c)) return null;
        if (c >= fit.reply) return null;
        return p + c >= fit.contextTokens - 1 ? { prompt: p, reply: c } : null;
    }

    /**
     * refreshRunner asks a runner to check, before a run, what may have
     * changed on its server since it connected (ModelRunner.refresh: an
     * Ollama model that now forwards to another host, #608), and says so.
     * It runs before the guard, so a model that now forwards is guarded and
     * asked about as off-machine for this run. It resolves '' when the run
     * can go on, or why it can't (the refresh failed): then nothing is sent.
     */
    async function refreshRunner(runner, step) {
        if (!runner || typeof runner.refresh !== 'function') return '';
        try {
            const ch = await runner.refresh();
            if (ch && ch.forwardedTo) step(`The model server now forwards ${runner.modelId} to ${runner.host}: it is off this machine for this run.`);
            return '';
        } catch (err) {
            if (isAbort(err)) throw err;
            return `${String((err && err.message) || err)} Nothing was sent.`;
        }
    }

    /**
     * generateCandidates is one Generate: the heuristic's candidate always;
     * with a loaded model, the model's own candidate, and a hybrid (the
     * model refining the heuristic's draft, with its gate 1 failures as
     * feedback) only when the heuristic's draft fails gate 1. Each is
     * checked by the engine, then ranked (GenerateCore.rankCandidates).
     *
     * @param {object} a {engine, source (checkCandidate's), samples
     *   ([{name, text}], for the prompt and feedback), runner (a loaded
     *   ModelRunner, or null), command, referenceDoc, signal, onStep(text),
     *   explain (the heuristic writes its <doc> of notes, #562), guard
     *   ({files, paths} for the sample guard when the runner's server is on
     *   another machine; default: the samples as files, offMachineCheck),
     *   confirmSend(text, host) and sendWhat (offMachineCheck's confirm and
     *   what: the question asked before samples leave the machine),
     *   contextTokens (default: the runner's, else MODEL's), replyTokens
     *   (the model-only reply budget and the floor, default MODEL's)}
     * @returns {Promise<{candidates: Array, heuristic: object, best: object, blocked: object|null}>}
     *   candidates best first. blocked is offMachineCheck's verdict when
     *   the guard kept the samples from leaving the machine: no model ran.
     *   An abort (signal) rejects with an AbortError.
     */
    async function generateCandidates(a) {
        const step = a.onStep || (() => {});
        step('Checking the heuristic draft…');
        // (Written for the allowlist the check judges it against, the
        // engine's latest: under version 6, notequal() for a header cell,
        // #889. None when the engine can't say: as before.)
        let allowlistVersion;
        try {
            allowlistVersion = await GC.latestAllowlistVersion(a.engine);
        } catch (err) {
            allowlistVersion = undefined;
        }
        // (The key=value readings of #984 only where generate-core/60's
        // template passes gate 1: heuristicCandidate.)
        const heuristic = withMeta(await GC.heuristicCandidate(a.engine, a.source, a.samples, { explain: !!a.explain, allowlistVersion }), { label: 'heuristic' });
        const heuristicTemplate = heuristic.template;
        const out = [heuristic];
        let blocked = null;
        const stale = a.runner ? await refreshRunner(a.runner, step) : '';
        if (stale) {
            blocked = { passed: false, scanned: false, message: stale, result: null };
            out.push(withModel(withMeta(failedCandidate('model', stale), { label: candidateLabel('model', a.runner) }), a.runner));
        }
        if (a.runner && !blocked && a.runner.leavesMachine) {
            step(`Checking the samples with the sample guard before they go to ${destination(a.runner)}…`);
            const g = await offMachineCheck(a.engine, a.runner, a.samples, a.guard, { referenceDoc: a.referenceDoc, confirm: a.confirmSend, what: a.sendWhat });
            if (!g.passed) {
                blocked = g;
                out.push(withModel(withMeta(failedCandidate('model', g.message), { label: candidateLabel('model', a.runner) }), a.runner));
            }
        }
        if (a.runner && !blocked) {
            const common = { command: a.command, referenceDoc: a.referenceDoc, signal: a.signal, contextTokens: a.contextTokens, replyTokens: a.replyTokens, onStep: step };
            step('The model is writing a template…');
            out.push(await modelRun(a.engine, a.source, a.runner, a.samples, 'model', Object.assign({ label: candidateLabel('model', a.runner) }, common)));
            if (!heuristic.error && !heuristic.gate1.passed) {
                step('The model is refining the heuristic draft…');
                const feedback = GC.buildFeedback(heuristic.gate1.failures, '', { samples: a.samples });
                out.push(await modelRun(a.engine, a.source, a.runner, a.samples, 'hybrid',
                    Object.assign({ label: candidateLabel('hybrid', a.runner), previous: { template: heuristicTemplate, feedback } }, common)));
            }
        }
        const candidates = GC.rankCandidates(out);
        return { candidates, heuristic, best: candidates[0], blocked };
    }

    /**
     * refineCandidate asks the model to correct a template: the current
     * template, its gate 1 failures and the person's note as feedback. A
     * refined heuristic draft is a hybrid; a model or hybrid one keeps its
     * generator.
     * @param {object} a {engine, source, samples, runner, template, generator,
     *   failures (gate 1), note, command, referenceDoc, signal, round,
     *   onStep(text), guard, confirmSend, sendWhat (as generateCandidates')}
     * A model server on another machine whose samples the guard flags
     * rejects with the guard's message (code "guard-blocked"): nothing is sent.
     */
    async function refineCandidate(a) {
        if (!a.runner) {
            throw new Error('refining needs the model: download it first');
        }
        const stale = await refreshRunner(a.runner, a.onStep || (() => {}));
        if (stale) {
            throw Object.assign(new Error(stale), { code: 'guard-blocked', guard: { passed: false, message: stale } });
        }
        const g = await offMachineCheck(a.engine, a.runner, a.samples, a.guard, { referenceDoc: a.referenceDoc, template: a.template, confirm: a.confirmSend, what: a.sendWhat });
        if (!g.passed) {
            throw Object.assign(new Error(g.message), { code: 'guard-blocked', guard: g });
        }
        const generator = a.generator === 'heuristic' ? 'hybrid' : (a.generator || 'model');
        const feedback = GC.buildFeedback(a.failures || [], a.note || '', { samples: a.samples });
        return modelRun(a.engine, a.source, a.runner, a.samples, generator, {
            label: candidateLabel(generator, a.runner, true), previous: { template: a.template, feedback: feedback || '- The user asks for a better template.' },
            command: a.command, referenceDoc: a.referenceDoc, signal: a.signal, round: a.round,
            contextTokens: a.contextTokens, replyTokens: a.replyTokens, onStep: a.onStep,
        });
    }

    /**
     * saveState says whether Save can run, and why not: library mode only,
     * a parser open, the check is of the exact text in Template, the engine
     * checked it, gate 1 passed, and gate 2 passed when a schema is bound.
     * s: {libraryOpen, parserOpen, busy, check, template (Template's text),
     * schemaBound, sampleEdits (the parser's samples have unsaved edits)}.
     * @returns {{enabled: boolean, reason: string}}
     */
    function saveState(s) {
        const no = reason => ({ enabled: false, reason });
        if (!s.libraryOpen) return no('Save needs a parser library: in the scratch pad, copy the template instead.');
        if (!s.parserOpen) return no('Open a parser, or create one with New parser…');
        if (s.busy) return no('Wait for the current run to finish.');
        const c = s.check;
        if (!c) return no('Generate a template first.');
        if (c.template !== s.template) return no('Checking the template as it is now…');
        if (c.error) return no(`The engine couldn't check the template: ${c.error}`);
        if (!c.gate1 || !c.gate1.passed) return no(`Gate 1 fails (${(c.gate1 && c.gate1.failures.length) || 0} failure${c.gate1 && c.gate1.failures.length === 1 ? '' : 's'}): fix them first.`);
        if (s.schemaBound && !(c.gate2 && c.gate2.passed)) return no('The bound schema fails gate 2: fix it or unbind it.');
        if (c.gate2 && !c.gate2.passed) return no('Gate 2 fails on the parser\'s schema: infer and bind a schema, or fix the template.');
        if (s.sampleEdits) return no('The parser\'s samples have unsaved edits: save or undo them first.');
        return { enabled: true, reason: '' };
    }

    /**
     * replaceWarning says what loading a generated template into Template
     * would replace without saving it, or '' when nothing would be lost:
     * edits since the panel last loaded a template (or, before that, any
     * text that differs from the saved template), and a human-made parser's
     * template. s: {current (Template's text), baseline (what the panel last
     * loaded, or the saved template, or ''), humanMade}.
     */
    function replaceWarning(s) {
        const cur = String(s.current || '');
        const parts = [];
        if (cur.trim() !== '' && cur !== String(s.baseline || '')) {
            parts.push('Template has edits that are not saved or generated: they will be replaced.');
        }
        if (s.humanMade && cur.trim() !== '') {
            parts.push('The open parser\'s template is human-made: Template will show the generated one instead (the saved file only changes when you Save, which asks again).');
        }
        return parts.join('\n');
    }

    /**
     * failureRows lists a check's gate 1 (and gate 2) failures for the panel
     * and Problems: one row per failure, at its first sample line, with the
     * input tab that shows that sample (inputOf maps sample → tab name)
     * and, for a scratch input with several samples (#585), which of its
     * samples it is (sampleOf maps sample → the input's sample name).
     */
    function failureRows(check, inputOf, sampleOf) {
        if (!check) return [];
        const map = inputOf || {};
        const smap = sampleOf || {};
        const rows = [];
        const add = (f, gate) => {
            const line = f.lines && f.lines.length ? f.lines[0] : (f.validation && f.validation.line) || 0;
            rows.push({
                gate, rule: f.rule, message: f.message, sample: f.sample || '',
                input: f.sample ? (map[f.sample] || f.sample) : '',
                inputSample: f.sample ? (smap[f.sample] || '') : '',
                line: line > 0 ? line : 0, lines: f.lines || [], templateLine: f.template_line || 0,
            });
        };
        ((check.gate1 && check.gate1.failures) || []).forEach(f => add(f, 1));
        ((check.gate2 && check.gate2.failures) || []).forEach(f => add(f, 2));
        return rows;
    }

    /**
     * rowTarget is where a failure row of the scratch pad goes: {input,
     * sample, line}, or {error} when its input, or its sample of an input
     * with several (#585), is gone since the check (deleted or renamed):
     * the row then says so rather than show the line in another sample.
     * tabs is the Input pane's (hasTab, hasSample).
     */
    function rowTarget(row, tabs) {
        if (!tabs || !tabs.hasTab(row.input)) {
            return { error: `Input "${row.input}" no longer exists; check again to update the failures.` };
        }
        if (row.inputSample && typeof tabs.hasSample === 'function' && !tabs.hasSample(row.input, row.inputSample)) {
            return { error: `Sample "${row.input}/${row.inputSample}" no longer exists; check again to update the failures.` };
        }
        return { input: row.input, sample: row.inputSample || undefined, line: row.line };
    }

    /**
     * scratchSamples turns the scratch pad's inputs into samples for the
     * generator and gate 1: one sample set, as a library parser's samples
     * are. inputs is {name: text} (one sample per input, as before #585)
     * or {name: sample set} (EditorSamples: each input's samples, in
     * order). Blank samples are left out, names made sample names
     * (GenerateCore.normalizeSamples: a lone sample goes by its input's
     * name, several by input-sample), with the maps back to each sample's
     * input tab (inputOf) and, for an input with several, its sample
     * (sampleOf).
     * @returns {{samples: Array<{name, text, expect_empty}>, inputOf: {[sample]: string}, sampleOf: {[sample]: string}}}
     */
    function scratchSamples(inputs) {
        const sets = {};
        for (const [name, v] of Object.entries(inputs || {})) {
            sets[name] = v && typeof v === 'object' && Array.isArray(v.samples) ? v : Samples.singleSet(typeof v === 'string' ? v : '');
        }
        const entries = Samples.sampleSetOf(sets);
        const samples = GC.normalizeSamples(entries.map(e => ({ name: e.name, text: e.text })));
        const inputOf = {};
        const sampleOf = {};
        samples.forEach((s, i) => {
            inputOf[s.name] = entries[i].input;
            if (sets[entries[i].input].samples.length > 1) {
                sampleOf[s.name] = entries[i].sample;
            }
        });
        return { samples, inputOf, sampleOf };
    }

    /**
     * provenanceFor is the provenance a save records for a candidate: its
     * generator, the model (not for a heuristic one), the allowlist version
     * it was checked under, and the reference doc's name and hash only when
     * the doc was in its prompt.
     */
    function provenanceFor(check, opts = {}) {
        return GC.buildProvenance({
            generator: check.generator,
            runner: check.generator === 'heuristic' ? undefined : opts.runner,
            modelId: check.generator === 'heuristic' ? undefined : (opts.modelId || check.modelId),
            modelVersion: check.generator === 'heuristic' ? undefined : (opts.modelVersion || check.modelVersion),
            allowlistVersion: check.allowlistVersion,
            referenceDoc: check.docUsed && opts.referenceDoc ? opts.referenceDoc : undefined,
        });
    }

    /**
     * statusText is a candidate's one-line status: gate 1 (and 2) and
     * unmatched lines; for a template that doesn't compile, just that (its
     * unmatched count would be every line, which means nothing).
     */
    function statusText(c) {
        if (c.error) return `not checked: ${c.error}`;
        if (GC.failsToCompile(c)) return 'doesn\'t compile';
        const g1 = c.gate1.passed ? 'gate 1 ✓' : `gate 1 ✗ ${c.gate1.failures.length}`;
        const g2 = c.gate2 ? (c.gate2.passed ? ' · gate 2 ✓' : ` · gate 2 ✗ ${c.gate2.failures.length}`) : '';
        return `${g1}${g2} · ${c.unmatched} unmatched${c.serverWarning ? ` · ⚠ ${c.serverWarning}` : ''}`;
    }

    // ------------------------------------------------------------------ DOM

    function el(tag, attrs = {}, ...children) {
        const e = document.createElement(tag);
        for (const [k, v] of Object.entries(attrs)) {
            if (k === 'class') e.className = v;
            else if (k === 'text') e.textContent = v;
            else if (k.startsWith('on')) e.addEventListener(k.slice(2), v);
            else if (v !== undefined && v !== null && v !== false) e.setAttribute(k, v === true ? '' : v);
        }
        for (const c of children) {
            if (c !== null && c !== undefined && c !== false) e.append(c);
        }
        return e;
    }

    /** Where the panel remembers its model-server settings (never the key: see KEY_STORE). */
    const SETTINGS_STORE = 'gottp.generate.modelSource';
    /** Where the API key is kept: sessionStorage, or localStorage when the person opts in. */
    const KEY_STORE = 'gottp.generate.serverKey';

    /**
     * serverSettings tidies stored model-source settings: {source ('webllm'
     * or 'server'), preset, baseURL, model, contextTokens, rememberKey,
     * thinking ("Let the model think", off unless set, #636)}.
     */
    function serverSettings(raw) {
        const r = raw && typeof raw === 'object' ? raw : {};
        const str = v => (typeof v === 'string' ? v : '');
        const n = Number(r.contextTokens);
        return {
            source: r.source === 'server' ? 'server' : 'webllm',
            preset: str(r.preset) || 'ollama',
            baseURL: str(r.baseURL) || 'http://localhost:11434/v1',
            model: str(r.model),
            contextTokens: Number.isInteger(n) && n > 0 ? n : null,
            rememberKey: r.rememberKey === true,
            thinking: r.thinking === true,
        };
    }

    function storageGet(kind, key) {
        try {
            const st = root[kind];
            return st ? st.getItem(key) : null;
        } catch (e) {
            return null;
        }
    }

    function storageSet(kind, key, value) {
        try {
            const st = root[kind];
            if (!st) return;
            if (value === null || value === '') st.removeItem(key);
            else st.setItem(key, value);
        } catch (e) {
            // Private windows and blocked storage: settings last this page only.
        }
    }

    async function unloadQuietly(runner) {
        try {
            await runner.unload();
        } catch (err) {
            // Best effort: it is no longer used either way.
        }
    }

    /**
     * createRunnerSlot holds the panel's one model (#608): current is the
     * loaded ModelRunner, loading the one loading. use(runner, progress)
     * unloads the current one and loads runner; when another use() or a
     * clear() came while it loaded, its result is stale: the runner is
     * unloaded (freeing WebLLM's GPU memory) and use() resolves
     * {status: 'stale'} without making it current. A stale load's failure is
     * dropped the same way. clear() unloads the current one and makes any
     * load still running stale.
     */
    function createRunnerSlot() {
        const slot = {
            current: null,
            loading: null,
            async use(runner, progress) {
                const old = slot.current;
                slot.current = null;
                slot.loading = runner;
                if (old && old !== runner) await unloadQuietly(old);
                try {
                    await runner.load(progress);
                } catch (err) {
                    if (slot.loading !== runner) {
                        await unloadQuietly(runner);
                        return { status: 'stale' };
                    }
                    slot.loading = null;
                    throw err;
                }
                if (slot.loading !== runner) {
                    await unloadQuietly(runner);
                    return { status: 'stale' };
                }
                slot.loading = null;
                slot.current = runner;
                return { status: 'ready' };
            },
            async clear() {
                const c = slot.current;
                slot.current = null;
                slot.loading = null;
                if (c) await unloadQuietly(c);
            },
        };
        return slot;
    }

    /**
     * createSendConfirmer returns confirmSend(text, key, kinds) for
     * offMachineCheck: it asks ask(text) the first time samples would go to
     * a server (key: sendKey, its origin and any forwarding target), and
     * again whenever a run sends a kind of text (kinds: sendKinds) the
     * person didn't see listed when they said yes there. A yes lasts until
     * the page is reloaded; a no is asked again next time.
     */
    function createSendConfirmer(ask) {
        const seen = new Map(); // key → Set of kinds agreed to
        return (text, key, kinds) => {
            const agreed = seen.get(key);
            const list = kinds || ['samples'];
            if (agreed && list.every(k => agreed.has(k))) return true;
            const ok = !!ask(text);
            if (ok) {
                // What the question listed: everything, as it names the reference doc and template either way.
                seen.set(key, new Set([...(agreed || []), ...list]));
            }
            return ok;
        };
    }

    /** sourceLocked: the model source can't change while a model loads or connects, or a run is going. */
    function sourceLocked(s) {
        return s.modelState === 'loading' || !!s.busy;
    }

    function formatBytes(n) {
        return n >= 1e9 ? `${(n / 1e9).toFixed(2)} GB` : `${Math.round(n / 1e6)} MB`;
    }

    class GeneratePanel {
        /**
         * @param {GottpEditor} app
         * @param {object} [opts] {engine (default wasmBridge), runnerFactory
         *   (modelId → ModelRunner; default GenerateWebLLM's), confirm}
         */
        constructor(app, opts = {}) {
            this.app = app;
            // wasm-bridge.js's wasmBridge is a top-level const: not a window property.
            this.engine = opts.engine || (typeof wasmBridge !== 'undefined' ? wasmBridge : null);
            this.runnerFactory = opts.runnerFactory || (id => root.GenerateWebLLM.createWebLLMRunner(id, {
                maxTokens: MODEL.replyTokens, contextTokens: MODEL.contextTokens, fallbackContextTokens: MODEL.fallbackContextTokens,
            }));
            // A model server's runner (js/generate-openai.js, #608).
            this.serverRunnerFactory = opts.serverRunnerFactory || (o => root.GenerateOpenAI.createOpenAIRunner(o));
            let stored = null;
            try {
                stored = JSON.parse(storageGet('localStorage', SETTINGS_STORE) || 'null');
            } catch (e) {
                stored = null;
            }
            this.settings = serverSettings(stored);
            this.serverModels = [];
            this.slot = createRunnerSlot();
            // Asks once per host this session before samples leave the machine (offMachineCheck).
            this.confirmSendOnce = createSendConfirmer(text => this.confirm(text));
            this.confirm = opts.confirm || (msg => window.confirm(msg));
            this.body = document.querySelector('#panel-generate .panel-body');
            this.runner = null; // a loaded ModelRunner
            this.loadingRunner = null; // the ModelRunner loading, for the loading line
            this.modelState = 'none'; // none | loading | ready | failed
            this.modelProgress = null;
            this.candidates = [];
            // {candidate, check, generator, inputOf, key}: the candidate this
            // panel generated and loaded into Template, for the parser (or
            // scratch pad) named by key. Only such a template can be saved
            // as generated; nothing else ever becomes one.
            this.current = null;
            // {template, gate2} after Infer schema with no generated
            // candidate: gate 2's verdict on the open template, feedback only.
            this.schemaCheck = null;
            this.baseline = null; // the text the panel last put in Template
            this.schema = null; // {module, schema} bound by Infer schema
            this.busy = false;
            this.status = '';
            this.abort = null;
            this.checkSeq = 0;
            this.recheckTimer = null;
            this.contextKey = this.contextKeyNow();
            this.applying = false;
            this.refineRound = 0;
            this.build();
            if (typeof templateEditor !== 'undefined' && templateEditor) {
                templateEditor.onDidChangeModelContent(() => this.onTemplateEdited());
            }
            const btn = document.querySelector('.rail-button[data-panel="generate"]');
            if (btn) btn.hidden = false;
            this.render();
        }

        // ---- What the panel generates from --------------------------------

        libraryOpen() {
            return !!(this.app.library && this.app.library.isOpen());
        }

        /** The open parser's entry, or null. */
        entry() {
            return this.libraryOpen() ? this.app.library.current : null;
        }

        /**
         * source is what a run generates from and checks against:
         * {samples, inputOf, check (checkCandidate's source), command, key}
         * or {error}.
         */
        source() {
            if (this.libraryOpen()) {
                const lib = this.app.library;
                const entry = lib.current;
                if (!entry) return { error: 'Open a parser in the Library panel, or create one with New parser….' };
                if (entry.multi_input) return { error: multiInputNote(entry.parser.path), multi: true };
                if (entry.samples.length === 0) return { error: `${entry.parser.path} has no samples: add one with + on the sample tabs.` };
                const files = lib.parserFiles(entry);
                const platformDir = entry.parser.path.split('/')[0];
                ['library.yaml', `${platformDir}/platform.yaml`].forEach(p => {
                    if (lib.files.has(p)) files[p] = lib.files.get(p);
                });
                const samples = entry.samples.map(s => ({ name: s.name, text: lib.sampleText(entry, s.name), expect_empty: !!s.expect_empty }));
                const inputOf = {};
                samples.forEach(s => { inputOf[s.name] = s.name; });
                const check = { files, parserDir: entry.parser.path };
                if (this.schema) check.schema = this.schema.schema;
                // The guard's files: the check's, with the library's own
                // guard.yaml (its acceptances), scanning the samples.
                const guardFiles = Object.assign({}, files);
                if (lib.files.has('guard.yaml')) guardFiles['guard.yaml'] = lib.files.get('guard.yaml');
                const guard = { files: guardFiles, paths: [`${entry.parser.path}/samples`] };
                return { samples, inputOf, check, guard, command: entry.parser.command, key: `lib:${entry.parser.path}` };
            }
            // Every input's samples are one sample set (#585).
            const tabs = this.app.inputTabs;
            const inputs = tabs ? (typeof tabs.sampleSets === 'function' ? tabs.sampleSets() : tabs.values()) : (this.app.state.inputs || {});
            const { samples, inputOf, sampleOf } = scratchSamples(inputs);
            if (samples.length === 0) return { error: 'Type or paste CLI output into an input first.' };
            const check = { samples };
            if (this.schema) check.schema = this.schema.schema;
            return { samples, inputOf, sampleOf, check, command: '', key: 'scratch' };
        }

        templateText() {
            return typeof templateEditor !== 'undefined' && templateEditor ? templateEditor.getValue() : (this.app.state.template || '');
        }

        /** The saved template of the open parser ('' in the scratch pad). */
        savedTemplate() {
            const e = this.entry();
            return e ? (this.app.library.fileText(e.template) || '') : '';
        }

        humanMade() {
            const e = this.entry();
            return !!e && (e.generator === 'human' || !!e.human_edited) && this.savedTemplate().trim() !== '';
        }

        /**
         * generatedShown: Template's candidate is one this panel generated
         * (or refined) in this session for what is open now. After a switch
         * of parser, or before any Generate, it is false, whatever text is
         * in Template: pasted text never becomes a generated template.
         */
        generatedShown() {
            return !!this.current && this.current.key === this.contextKeyNow();
        }

        referenceDoc() {
            const text = this.ui.docText.value;
            if (!text.trim()) return null;
            return { name: this.ui.docName.value.trim() || 'pasted reference doc', text };
        }

        /**
         * contextChanged: the library opened or closed, or another parser is
         * open. Candidates are for the samples they were made from, so they go.
         */
        contextKeyNow() {
            return this.libraryOpen() ? `lib:${this.entry() ? this.entry().parser.path : ''}` : 'scratch';
        }

        /**
         * draftSchemaNow is the schema library mode keeps bound for the open
         * parser (its draft's, until saved or unbound), or null: the panel
         * shows it again when that parser is opened again.
         */
        draftSchemaNow() {
            const e = this.entry();
            const lib = this.app.library;
            if (!e || !lib || typeof lib.draftSchema !== 'function') return null;
            return lib.draftSchema(e.parser.path);
        }

        /**
         * keepDraftSchema gives library mode the schema now bound (or none)
         * for the open parser: kept in its draft beside the yang= template,
         * checked by its verdict and written by its Save parser, for
         * single-command and multi-input parsers alike (#536). Called once
         * the template is in place, so the verdict runs once on both.
         */
        keepDraftSchema() {
            const e = this.entry();
            const lib = this.app.library;
            if (e && lib && typeof lib.setDraftSchema === 'function') lib.setDraftSchema(e.parser.path, this.schema);
        }

        /**
         * inferDropped reports whether the parser changed (or the library
         * opened or closed) since an Infer schema run started at key: its
         * result is for the parser it started on, so none of it lands on the
         * one open now (#541).
         */
        inferDropped(key) {
            if (key === this.contextKeyNow()) return false;
            this.app.showNotification('Infer schema was dropped: the parser changed while it ran. Run it again on this parser.', 'warning');
            return true;
        }

        /** schemaChanged tells library mode the bound schema changed: its verdict says what it checks. */
        schemaChanged() {
            const lib = this.app.library;
            if (lib && typeof lib.schemaBindingChanged === 'function') lib.schemaBindingChanged();
        }

        contextChanged() {
            const key = this.contextKeyNow();
            if (key !== this.contextKey) {
                const hadSchema = !!this.schema;
                this.contextKey = key;
                this.checkSeq++;
                clearTimeout(this.recheckTimer);
                this.candidates = [];
                this.current = null;
                this.baseline = null;
                this.schema = this.draftSchemaNow();
                this.schemaCheck = null;
                this.setProblems(null);
                if (hadSchema || this.schema) this.schemaChanged();
            }
            this.render();
        }

        // ---- Actions ------------------------------------------------------

        /** generate runs the heuristic, and with the model loaded the model candidates. */
        async generate() {
            if (this.busy) return;
            const src = this.source();
            if (src.error) {
                this.app.showNotification(src.error, 'warning');
                return;
            }
            const warn = replaceWarning({ current: this.templateText(), baseline: this.baseline !== null ? this.baseline : this.savedTemplate(), humanMade: this.humanMade() && this.baseline === null });
            if (warn && !this.confirm(`${warn}\n\nGenerate anyway?`)) return;
            const doc = this.referenceDoc();
            await this.run(async signal => {
                const res = await generateCandidates({
                    engine: this.engine, source: src.check, samples: src.samples, runner: this.modelState === 'ready' ? this.runner : null,
                    command: src.command, referenceDoc: doc && doc.text, signal, onStep: t => this.setStatus(t),
                    explain: this.app.state.explainTemplates !== false, guard: src.guard,
                    confirmSend: (text, key, kinds) => this.confirmSend(text, key, kinds),
                    sendWhat: { inputs: src.samples.map(x => x.name), referenceDoc: doc ? doc.name : '', template: false },
                });
                this.candidates = res.candidates;
                this.refineRound = 0;
                this.load(res.best, src);
                const passed = res.best.gate1.passed;
                if (res.blocked) {
                    this.app.showNotification(res.blocked.message, res.blocked.declined ? 'info' : 'error');
                    return;
                }
                this.app.showNotification(passed ? `Loaded the ${res.best.label} candidate: gate 1 passes.` : `Loaded the best candidate (${res.best.label}): gate 1 fails, see its failures.`, passed ? 'success' : 'warning');
            });
        }

        /** refine asks the model to fix the template in Template: its failures and the note. */
        async refine() {
            if (this.busy || !this.runner || this.modelState !== 'ready') return;
            const src = this.source();
            if (src.error) {
                this.app.showNotification(src.error, 'warning');
                return;
            }
            const template = this.templateText();
            const check = this.current && this.current.check && this.current.check.template === template ? this.current.check : null;
            const generator = this.current ? this.current.generator : 'model';
            const doc = this.referenceDoc();
            const note = this.ui.note.value;
            await this.run(async signal => {
                this.setStatus('The model is refining the template…');
                const failures = check ? check.gate1.failures : (await GC.checkCandidate(this.engine, src.check, template, { generator, keyValue: this.keyValue() })).gate1.failures;
                const c = await refineCandidate({
                    engine: this.engine, source: src.check, samples: src.samples, runner: this.runner, template, generator, failures, note,
                    command: src.command, referenceDoc: doc && doc.text, signal, round: ++this.refineRound, onStep: t => this.setStatus(t),
                    guard: src.guard, confirmSend: (text, key, kinds) => this.confirmSend(text, key, kinds),
                    sendWhat: { inputs: src.samples.map(x => x.name), referenceDoc: doc ? doc.name : '', template: true },
                });
                this.candidates = GC.rankCandidates(this.candidates.concat([c]));
                if (c.error) {
                    this.app.showNotification(`The model's reply couldn't be used: ${c.error}`, 'error');
                    return;
                }
                this.load(c, src);
                this.ui.note.value = '';
                this.app.showNotification(c.gate1.passed ? 'Refined: gate 1 passes.' : `Refined: gate 1 still fails (${c.gate1.failures.length}).`, c.gate1.passed ? 'success' : 'warning');
            });
        }

        /**
         * confirmSend asks, once per host this session, before samples go to
         * a model server on another machine (offMachineConfirmText).
         */
        confirmSend(text, key, kinds) {
            return this.confirmSendOnce(text, key, kinds);
        }

        /** loadCandidate puts another candidate into Template, asking first when that drops edits. */
        loadCandidate(c) {
            if (this.busy || !c || c.error) return;
            const warn = replaceWarning({ current: this.templateText(), baseline: this.baseline !== null ? this.baseline : this.savedTemplate(), humanMade: this.humanMade() && this.baseline === null });
            if (warn && !this.confirm(`${warn}\n\nLoad the ${c.label} candidate?`)) return;
            const src = this.source();
            if (src.error) return;
            this.load(c, src);
        }

        /**
         * keyValue: the candidate shown is a heuristic template built with
         * the #984 readings on (heuristicCandidate's 'kept'), so a check of
         * it uses that build's rows in doubt.
         */
        keyValue() {
            return !!(this.current && this.current.candidate && this.current.candidate.keyValue === 'kept');
        }

        /** load shows a checked candidate in Template (no question asked). */
        load(c, src) {
            this.current = { candidate: c, check: c, generator: c.generator, inputOf: src.inputOf, sampleOf: src.sampleOf, key: src.key };
            this.schemaCheck = null;
            this.baseline = c.template;
            this.setTemplate(c.template);
            this.showCheck();
        }

        setTemplate(text) {
            if (this.templateText() === text) return;
            this.applying = true;
            try {
                templateEditor.setValue(text);
            } finally {
                this.applying = false;
            }
            this.app.expandPane && this.app.expandPane('template');
        }

        /** onInputsEdited: the scratch pad's inputs changed; the shown check is re-run. */
        onInputsEdited() {
            if (this.libraryOpen()) return;
            if (this.current) {
                clearTimeout(this.recheckTimer);
                this.recheckTimer = setTimeout(() => this.recheck(), 500);
            }
            if (this.app.shell && this.app.shell.openId() === 'generate') this.render();
        }

        /** onTemplateEdited re-checks a hand-edited template, so Save follows the engine. */
        onTemplateEdited() {
            if (!this.current || this.applying) {
                if (this.current) this.render();
                return;
            }
            clearTimeout(this.recheckTimer);
            this.render();
            this.recheckTimer = setTimeout(() => this.recheck(), 500);
        }

        async recheck() {
            if (!this.current) return;
            const src = this.source();
            if (src.error) {
                this.render();
                return;
            }
            const seq = ++this.checkSeq;
            const template = this.templateText();
            const c = await GC.checkCandidate(this.engine, src.check, template, { generator: this.current.generator, keyValue: this.keyValue() });
            if (seq !== this.checkSeq || !this.current) return;
            c.docUsed = this.current.candidate.docUsed;
            c.label = this.current.candidate.label;
            this.current.check = c;
            this.current.inputOf = src.inputOf;
            this.current.sampleOf = src.sampleOf;
            this.showCheck();
        }

        /** inferSchema binds the schema the engine's inferrer derives from the template and samples (gate 2). */
        async inferSchema() {
            if (this.busy) return;
            const src = this.source();
            if (src.multi) {
                await this.inferMultiInputSchema(this.entry());
                return;
            }
            if (src.error) {
                this.app.showNotification(src.error, 'warning');
                return;
            }
            const template = this.templateText();
            if (!template.trim()) {
                this.app.showNotification('Generate a template first: the schema is inferred from it.', 'warning');
                return;
            }
            const key = this.contextKeyNow();
            await this.run(async () => {
                this.setStatus('Inferring a schema…');
                const resolved = await GC.resolveSource(this.engine, Object.assign({}, src.check, { schema: null }));
                const files = GC.scratchFiles(resolved, template, { generator: 'human' });
                const dir = resolved.dir || GC.SCRATCH.dir;
                const res = await this.engine.engineInferSchema(files, dir, {});
                if (this.inferDropped(key)) return;
                if (res.error || !res.result) {
                    this.app.showNotification(`The schema inferrer failed: ${res.error || 'no result'}`, 'error');
                    return;
                }
                const r = res.result;
                if (!r.passed) {
                    const why = (r.failures || []).slice(0, 3).map(f => `${f.rule}: ${f.message}`).join('; ');
                    this.app.showNotification(`No schema: ${r.message}${why ? ` (${why})` : ''}`, 'error');
                    return;
                }
                this.schema = { module: r.module, schema: r.schema };
                this.app.state.yangModules = Object.assign({}, this.app.state.yangModules || {}, { [r.module]: r.schema });
                if (typeof this.app.updateYANGModulesList === 'function') this.app.updateYANGModulesList();
                this.schemaChanged();
                if (!this.generatedShown()) {
                    // No candidate this panel generated is in Template: bind
                    // the schema only. Gate 2 runs on the open template as
                    // feedback; the template stays what it is (library
                    // mode's Save parser saves it), never a generated one.
                    this.current = null;
                    this.setTemplate(r.template);
                    this.keepDraftSchema();
                    const c = await GC.checkCandidate(this.engine, Object.assign({}, src.check, { schema: r.schema }), r.template, { generator: 'model' });
                    // The schema is in this parser's draft; a switch since then leaves the check unshown.
                    if (key !== this.contextKeyNow()) return;
                    this.schemaCheck = { template: r.template, gate2: c.error ? null : c.gate2, error: c.error };
                    const ok = !c.error && c.gate2 && c.gate2.passed;
                    if (!ok && this.ui) this.ui.schemaSection.open = true;
                    this.render();
                    this.app.showNotification(`Bound schema ${r.module}: gate 2 ${c.error ? `not checked (${c.error})` : ok ? 'passes' : 'fails'} on the open template. Generate a template to save one from this panel.`, ok ? 'success' : 'warning');
                    return;
                }
                this.baseline = r.template;
                this.setTemplate(r.template);
                this.keepDraftSchema();
                const generator = this.current.generator;
                const c = await GC.checkCandidate(this.engine, Object.assign({}, src.check, { schema: r.schema }), r.template, { generator, keyValue: this.keyValue() });
                if (key !== this.contextKeyNow() || !this.current) return;
                c.docUsed = this.current.candidate.docUsed;
                c.label = this.current.candidate.label;
                this.current.check = c;
                this.showCheck();
                this.app.showNotification(`Bound schema ${r.module}: gate 2 ${c.gate2 && c.gate2.passed ? 'passes' : 'fails'}.`, c.gate2 && c.gate2.passed ? 'success' : 'warning');
            });
        }

        /**
         * inferMultiInputSchema is Infer schema on a multi-input parser: the
         * engine's inferrer over the parser as edited (its template as in
         * Template, every sample set, each parsed as one set), with the
         * library's namespace base. The schema is bound and the template
         * gets its yang= bindings; library mode's verdict then checks the
         * bound schema (gate 2 over the open set) and its Save writes it as
         * schema.yang with the template. Nothing is generated.
         */
        async inferMultiInputSchema(entry) {
            const template = this.templateText();
            if (!template.trim()) {
                this.app.showNotification('The template is empty: the schema is inferred from it.', 'warning');
                return;
            }
            const lib = this.app.library;
            const key = this.contextKeyNow();
            await this.run(async () => {
                this.setStatus('Inferring a schema…');
                const files = Object.assign({}, lib.parserFiles(entry));
                const platformDir = entry.parser.path.split('/')[0];
                ['library.yaml', `${platformDir}/platform.yaml`].forEach(p => {
                    if (lib.files.has(p)) files[p] = lib.files.get(p);
                });
                files[entry.template] = new TextEncoder().encode(template);
                const res = await this.engine.engineInferSchema(files, entry.parser.path, {});
                if (this.inferDropped(key)) return;
                if (res.error || !res.result) {
                    this.app.showNotification(`The schema inferrer failed: ${res.error || 'no result'}`, 'error');
                    return;
                }
                const r = res.result;
                if (!r.passed) {
                    const why = (r.failures || []).slice(0, 3).map(f => `${f.rule}: ${f.message}`).join('; ');
                    this.app.showNotification(`No schema: ${r.message}${why ? ` (${why})` : ''}`, 'error');
                    return;
                }
                this.current = null;
                this.schemaCheck = null;
                this.schema = { module: r.module, schema: r.schema };
                this.app.state.yangModules = Object.assign({}, this.app.state.yangModules || {}, { [r.module]: r.schema });
                if (typeof this.app.updateYANGModulesList === 'function') this.app.updateYANGModulesList();
                this.setTemplate(r.template);
                // Kept in the parser's draft with its yang= template edits,
                // so a switch of parser keeps both until Save writes them;
                // library mode's verdict runs again on both.
                this.keepDraftSchema();
                this.schemaChanged();
                this.app.showNotification(`Bound schema ${r.module}, proved by gate 2 on every sample set. Save parser writes it as schema.yang with the template.`, 'success');
            });
        }

        unbindSchema() {
            if (!this.schema || this.busy) return;
            const mod = this.schema.module;
            this.schema = null;
            this.keepDraftSchema();
            this.schemaCheck = null;
            if (this.app.state.yangModules && this.app.state.yangModules[mod] !== undefined) {
                delete this.app.state.yangModules[mod];
                if (typeof this.app.updateYANGModulesList === 'function') this.app.updateYANGModulesList();
            }
            this.schemaChanged();
            this.recheck();
            this.render();
        }

        /** save writes the template as a generated, unapproved parser (library mode). */
        async save() {
            const entry = this.entry();
            const st = this.saveState();
            if (!st.enabled || !entry) {
                if (st.reason) this.app.showNotification(st.reason, 'warning');
                return;
            }
            if (!this.generatedShown() || !this.current.check) return;
            const check = this.current.check;
            const template = this.templateText();
            const gen = check.generator;
            if (template !== this.baseline &&
                !this.confirm(`Template has edits since the ${this.current.candidate.label} candidate was loaded. Save it as a ${gen}-generated parser anyway? It stays unapproved until a person approves it, and gate 1 judges it as generated (the template allowlist applies).`)) {
                return;
            }
            const doc = this.referenceDoc();
            const made = this.current.candidate;
            const provenance = provenanceFor(check, {
                runner: this.runner || undefined,
                // The model that made the candidate, even after a switch of model.
                modelId: made.modelId, modelVersion: made.modelVersion,
                referenceDoc: doc && check.docUsed ? { name: doc.name, hash: await GC.referenceDocHash(doc.text) } : undefined,
            });
            const lib = this.app.library;
            await this.run(async () => {
                this.setStatus('Saving…');
                const r = await lib.saveGenerated({
                    platform: entry.parser.platform, software_version: entry.parser.software_version, command: entry.parser.command,
                    template, schema: this.schema ? this.schema.schema : null, provenance,
                    samples: entry.samples.map(s => ({ name: s.name, text: lib.sampleText(entry, s.name), expect_empty: !!s.expect_empty })),
                });
                if (r.status === 'saved') {
                    this.baseline = template;
                    this.app.showNotification(`Saved ${r.result.path} as a ${gen}-generated parser, unapproved: a person approves it with Approve parser.`, 'success');
                } else if (r.status === 'unchanged') {
                    this.app.showNotification('Nothing to save: the parser already holds this template.', 'info');
                } else if (r.status === 'cancelled') {
                    this.app.showNotification('Not saved.', 'info');
                } else {
                    lib.showProblemsDialog('Saving the generated parser failed', r.error || 'unknown error', r.problems || []);
                }
            });
        }

        async copyTemplate() {
            const text = this.templateText();
            try {
                await navigator.clipboard.writeText(text);
                this.app.showNotification('Template copied.', 'success');
            } catch (err) {
                this.app.showNotification(`Couldn't copy: ${err.message || err}`, 'error');
            }
        }

        /**
         * downloadModel loads the model on the person's click only: it asks
         * the browser to keep the files (navigator.storage.persist()), checks
         * the space, then downloads (or opens from this origin's cache).
         */
        async downloadModel() {
            if (this.modelState === 'loading' || (this.modelState === 'ready' && this.runner && this.runner.source !== 'server')) return;
            if (typeof navigator === 'undefined' || !navigator.gpu) {
                this.app.showNotification('This browser has no WebGPU, which the model needs (use a recent Chrome or Edge).', 'error');
                return;
            }
            try {
                if (navigator.storage && navigator.storage.persist) await navigator.storage.persist();
            } catch (err) {
                // Best effort: without it the browser may evict the files later.
            }
            try {
                if (navigator.storage && navigator.storage.estimate) {
                    const e = await navigator.storage.estimate();
                    const free = (e.quota || 0) - (e.usage || 0);
                    if (e.quota && free < MODEL.bytes * 1.1 &&
                        !this.confirm(`The browser offers about ${formatBytes(free)} of storage here, and the model needs ${MODEL.sizeText}. Download anyway?`)) {
                        return;
                    }
                }
            } catch (err) {
                // No estimate: go on.
            }
            await this.useRunner(this.runnerFactory(MODEL.id));
        }

        /**
         * contextTokens is the context window prompts are fitted to: the
         * loaded model's (ModelRunner.contextTokens, which says whether the
         * larger window or the fallback loaded), else MODEL.contextTokens.
         * generateCandidates and refineCandidate read it from the runner
         * themselves; renderDocInfo uses this.
         */
        contextTokens() {
            return runnerContextTokens(this.modelState === 'ready' ? this.runner : null);
        }

        /**
         * useRunner loads a ModelRunner (the WebLLM one, or a custom model
         * behind the same interface) and makes it the panel's model.
         */
        async useRunner(runner) {
            if (!GC.isModelRunner(runner)) throw new TypeError('not a ModelRunner');
            // One model at a time (createRunnerSlot): the one in use goes,
            // and a load overtaken by another, or by a switch of source, is
            // unloaded when it ends instead of becoming the panel's model.
            this.runner = null;
            this.modelState = 'loading';
            this.loadingRunner = runner;
            this.modelProgress = { progress: 0, text: 'Starting…' };
            this.render();
            try {
                const r = await this.slot.use(runner, p => {
                    if (this.slot.loading !== runner) return;
                    this.modelProgress = p;
                    this.renderModel();
                });
                if (r.status === 'stale') return;
                this.runner = runner;
                this.modelState = 'ready';
                this.app.showNotification(`${runner.label || runner.modelId} is ready: Generate adds model candidates.`, 'success');
            } catch (err) {
                this.modelState = 'failed';
                this.modelProgress = { progress: 0, text: String(err.message || err) };
                const server = runner.source === 'server';
                this.app.showNotification(server ? `Couldn't use the model server: ${err.message || err}` : `The model didn't load: ${err.message || err}`, 'error');
                if (server && err.code === 'no-context' && this.ui) this.ui.serverContext.focus();
            }
            this.render();
        }

        // ---- The model source: in this browser, or a model server --------

        /** saveSettings remembers the model-source settings in this browser, and the key where the person chose. */
        saveSettings() {
            const ui = this.ui;
            const ctx = Number(ui.serverContext.value);
            this.settings = serverSettings({
                source: ui.sourceSelect.value, preset: ui.serverPreset.value, baseURL: ui.serverURL.value.trim(),
                model: ui.serverModel.value.trim(), contextTokens: Number.isInteger(ctx) && ctx > 0 ? ctx : null,
                rememberKey: ui.serverRemember.checked, thinking: ui.serverThink.checked,
            });
            // The connected server's runner follows the box from the next run.
            if (this.runner && this.runner.source === 'server') this.runner.thinking = this.settings.thinking;
            storageSet('localStorage', SETTINGS_STORE, JSON.stringify(this.settings));
            const key = ui.serverKey.value;
            storageSet(this.settings.rememberKey ? 'localStorage' : 'sessionStorage', KEY_STORE, key || null);
            storageSet(this.settings.rememberKey ? 'sessionStorage' : 'localStorage', KEY_STORE, null);
        }

        /** setSource switches between WebLLM and a model server: the model in use goes. */
        async setSource(source) {
            this.saveSettings();
            // The model in use goes; a load still running is dropped when it ends.
            this.runner = null;
            this.loadingRunner = null;
            this.modelState = 'none';
            this.modelProgress = null;
            await this.slot.clear();
            this.render();
        }

        /** pickPreset fills the base URL of a known server. */
        pickPreset(kind) {
            const p = root.GenerateOpenAI && root.GenerateOpenAI.PRESETS.find(x => x.kind === kind);
            if (p) this.ui.serverURL.value = p.baseURL;
            this.saveSettings();
        }

        serverOptions() {
            const ui = this.ui;
            const ctx = Number(ui.serverContext.value);
            return {
                baseURL: ui.serverURL.value, model: ui.serverModel.value, apiKey: ui.serverKey.value || undefined,
                contextTokens: Number.isInteger(ctx) && ctx > 0 ? ctx : undefined, maxTokens: MODEL.replyTokens,
                thinking: ui.serverThink.checked,
            };
        }

        /** listServerModels fills the model picker from the server's GET /v1/models. */
        async listServerModels() {
            const o = this.serverOptions();
            this.saveSettings();
            try {
                const ids = await root.GenerateOpenAI.listModels(o.baseURL, { apiKey: o.apiKey });
                this.serverModels = ids;
                this.ui.serverModelList.replaceChildren(...ids.map(id => el('option', { value: id })));
                if (!this.ui.serverModel.value && ids.length) this.ui.serverModel.value = ids[0];
                this.saveSettings();
                this.app.showNotification(ids.length ? `The server lists ${ids.length} model${ids.length === 1 ? '' : 's'}: pick one under Model.` : 'The server lists no models: type the model\'s name.', ids.length ? 'success' : 'warning');
            } catch (err) {
                this.app.showNotification(`Couldn't list the server's models: ${err.message || err}`, 'error');
            }
            this.render();
        }

        /** connectServer checks the connection to the model server and makes its model the panel's. */
        async connectServer() {
            if (this.modelState === 'loading' || this.busy) return;
            this.saveSettings();
            let runner;
            try {
                runner = this.serverRunnerFactory(this.serverOptions());
            } catch (err) {
                this.app.showNotification(err.message || String(err), 'warning');
                return;
            }
            await this.useRunner(runner);
        }

        cancel() {
            if (this.abort) this.abort.abort();
        }

        /** run runs one action with the panel busy, a Cancel for the model, and errors shown. */
        async run(fn) {
            this.busy = true;
            this.abort = new AbortController();
            this.render();
            try {
                await fn(this.abort.signal);
            } catch (err) {
                if (isAbort(err)) {
                    this.app.showNotification('Cancelled.', 'info');
                } else if (err && err.code === 'guard-blocked') {
                    this.app.showNotification(err.message, err.guard && err.guard.declined ? 'info' : 'error');
                } else {
                    console.error(err);
                    this.app.showNotification(`Generate failed: ${err.message || err}`, 'error');
                }
            } finally {
                this.busy = false;
                this.abort = null;
                this.status = '';
                this.render();
            }
        }

        setStatus(text) {
            this.status = text;
            if (this.ui) this.ui.status.textContent = text;
        }

        // ---- Failures and Problems ----------------------------------------

        showCheck() {
            const check = this.current && this.current.check;
            // A gate 2 failure is fixed in the Schema section: show it.
            if (check && check.gate2 && !check.gate2.passed && this.ui) this.ui.schemaSection.open = true;
            this.setProblems(check ? failureRows(check, this.current.inputOf, this.current.sampleOf) : null);
            this.render();
        }

        setProblems(rows) {
            if (typeof this.app.setGenerateProblems === 'function') this.app.setGenerateProblems(rows && rows.length ? rows : null);
            if (this.app.shell) this.app.shell.setRailBadge('generate', rows ? rows.length : 0);
        }

        /** goTo shows a failure's sample line: its input tab (or sample), then the line. */
        goTo(row) {
            if (row.line > 0 && row.input) {
                if (this.libraryOpen()) {
                    const lib = this.app.library;
                    if (lib.sample !== row.sample && lib.current && lib.current.samples.some(s => s.name === row.sample)) {
                        lib.selectSample(row.sample);
                    }
                    this.app.revealInput(null, row.line, 1);
                } else {
                    const to = rowTarget(row, this.app.inputTabs);
                    if (to.error) {
                        this.app.showNotification(to.error, 'warning');
                    } else {
                        this.app.revealInput(to.input, to.line, 1, to.sample);
                    }
                }
                return;
            }
            if (row.templateLine > 0) this.app.revealTemplateLine(row.templateLine);
        }

        saveState() {
            const entry = this.entry();
            const lib = this.app.library;
            return saveState({
                libraryOpen: this.libraryOpen(), parserOpen: !!entry, busy: this.busy,
                check: this.generatedShown() ? this.current.check : null, template: this.templateText(), schemaBound: !!this.schema,
                // The template and a bound schema are this panel's to save.
                sampleEdits: !!entry && lib.changedFiles(entry.parser.path).some(f => f.path !== entry.template && f.path !== `${entry.parser.path}/schema.yang`),
            });
        }

        // ---- Rendering ----------------------------------------------------

        build() {
            const ui = {};
            ui.source = el('p', { class: 'gen-source' });
            ui.unverified = el('p', { class: 'gen-warning', hidden: true, text: 'One sample: generalization unverified. Add another sample to check that the template generalizes.' });
            ui.newParser = el('button', { class: 'button-secondary', text: 'New parser…', title: 'Create a parser with Library → New parser, then generate for its samples', onclick: () => this.app.library.newParserDialog() });
            ui.modelLine = el('p', { class: 'gen-model-line' });
            ui.modelButton = el('button', { class: 'button-secondary', text: `Download model (${MODEL.sizeText})`, title: `${MODEL.label} runs in this browser (WebGPU). It downloads only when you click, once, and is cached for this site. Running it takes GPU memory for the model and ${MODEL.kvCacheText} for its ${MODEL.contextTokens}-token context window.`, onclick: () => this.downloadModel() });
            ui.progress = el('progress', { class: 'gen-progress', max: '1', value: '0', hidden: true });
            // The model source (#608): in this browser, or a model server.
            const st = this.settings;
            ui.sourceSelect = el('select', { class: 'gen-input', 'aria-label': 'Model source', onchange: () => this.setSource(ui.sourceSelect.value) },
                el('option', { value: 'webllm', text: `In this browser (${MODEL.label}, WebLLM)` }),
                el('option', { value: 'server', text: 'A model server (Ollama, LM Studio, llama.cpp, …)' }));
            ui.sourceSelect.value = st.source;
            const presets = (root.GenerateOpenAI && root.GenerateOpenAI.PRESETS) || [];
            ui.serverPreset = el('select', { class: 'gen-input', 'aria-label': 'Server', onchange: () => this.pickPreset(ui.serverPreset.value) },
                ...presets.map(p => el('option', { value: p.kind, text: p.label })), el('option', { value: 'other', text: 'Other (OpenAI-compatible)' }));
            ui.serverPreset.value = st.preset;
            ui.serverURL = el('input', { type: 'url', class: 'gen-input', placeholder: 'http://localhost:11434/v1', 'aria-label': 'Base URL', value: st.baseURL, onchange: () => this.saveSettings() });
            ui.serverModelList = el('datalist', { id: 'gen-server-models' });
            ui.serverModel = el('input', { type: 'text', class: 'gen-input', list: 'gen-server-models', placeholder: 'Model, e.g. qwen2.5-coder:14b', 'aria-label': 'Model', value: st.model, onchange: () => this.saveSettings() });
            ui.serverKey = el('input', { type: 'password', class: 'gen-input', placeholder: 'API key (only for a server that needs one)', 'aria-label': 'API key', autocomplete: 'off', onchange: () => this.saveSettings() });
            ui.serverKey.value = storageGet(st.rememberKey ? 'localStorage' : 'sessionStorage', KEY_STORE) || '';
            ui.serverRemember = el('input', { type: 'checkbox', onchange: () => this.saveSettings() });
            ui.serverRemember.checked = st.rememberKey;
            // A change shows at once: the connected line and the reference doc's fit both depend on it.
            ui.serverThink = el('input', { type: 'checkbox', onchange: () => { this.saveSettings(); this.render(); } });
            ui.serverThink.checked = st.thinking;
            ui.serverContext = el('input', { type: 'number', min: '512', step: '512', class: 'gen-input', placeholder: 'Context tokens: from the server', 'aria-label': 'Context tokens', value: st.contextTokens || undefined, onchange: () => this.saveSettings() });
            ui.serverList = el('button', { class: 'button-secondary', text: 'List models', title: 'Ask the server for its models (GET /v1/models)', onclick: () => this.listServerModels() });
            ui.serverConnect = el('button', { class: 'button-secondary', text: 'Test connection', title: 'Connect to the server, find the model and its context size, and use it for Generate', onclick: () => this.connectServer() });
            ui.webllmBox = el('div', {}, el('div', { class: 'gen-row' }, ui.modelButton));
            ui.serverBox = el('div', {},
                ui.serverPreset, ui.serverURL, ui.serverModel, ui.serverModelList, ui.serverKey,
                el('label', { class: 'lib-muted gen-small gen-check' }, ui.serverRemember, ' Remember the key in this browser (otherwise it is kept for this tab only)'),
                ui.serverContext,
                el('label', { class: 'lib-muted gen-small gen-check', title: 'Off: the panel asks the server to turn the model\'s thinking off, so the whole reply budget goes on the template. On: the model may think first, with its own allowance on top of the reply budget, within the context window.' },
                    ui.serverThink, ' Let the model think (slower; off asks the server to turn thinking off)'),
                el('div', { class: 'gen-row' }, ui.serverList, ui.serverConnect));
            ui.docName = el('input', { type: 'text', class: 'gen-input', placeholder: 'Name (e.g. cli-reference-17.3.txt)', 'aria-label': 'Reference doc name' });
            ui.docText = el('textarea', { class: 'gen-textarea', rows: '5', placeholder: 'Paste the vendor documentation for this command (optional). The model reads it, cut to fit its context window; only its name and hash are recorded.', 'aria-label': 'Reference doc text' });
            ui.docInfo = el('p', { class: 'lib-muted gen-small' });
            ui.docText.addEventListener('input', () => this.renderDocInfo());
            ui.generate = el('button', { class: 'button-primary', text: '✨ Generate', onclick: () => this.generate() });
            ui.cancel = el('button', { class: 'button-secondary', text: 'Cancel', hidden: true, onclick: () => this.cancel() });
            ui.status = el('span', { class: 'lib-muted gen-small', role: 'status', 'aria-live': 'polite' });
            ui.candidates = el('ul', { class: 'gen-candidates' });
            ui.verdict = el('p', { class: 'gen-verdict' });
            ui.failures = el('ul', { class: 'gen-failures' });
            ui.note = el('textarea', { class: 'gen-textarea', rows: '2', placeholder: 'A note for the model (optional), e.g. "speed is a number"', 'aria-label': 'Note for the model' });
            ui.refine = el('button', { class: 'button-secondary', text: 'Refine with feedback', title: 'Send the current failures and your note to the model', onclick: () => this.refine() });
            ui.schemaLine = el('p', { class: 'lib-muted gen-small' });
            ui.schemaSection = null;
            ui.infer = el('button', { class: 'button-secondary', text: 'Infer schema', title: 'Infer a YANG schema from the template and samples, bind it, and run gate 2', onclick: () => this.inferSchema() });
            ui.unbind = el('button', { class: 'button-secondary', text: 'Unbind', onclick: () => this.unbindSchema() });
            ui.save = el('button', { class: 'button-primary', text: 'Save parser (unapproved)', onclick: () => this.save() });
            ui.copy = el('button', { class: 'button-secondary', text: 'Copy template', onclick: () => this.copyTemplate() });
            ui.saveWhy = el('p', { class: 'lib-muted gen-small' });
            const section = (title, open, ...kids) => el('details', { class: 'panel-section', open: open || undefined }, el('summary', { text: title }), el('div', { class: 'panel-section-body' }, ...kids));
            this.body.replaceChildren(
                el('div', { class: 'gen-block' }, ui.source, ui.unverified, ui.newParser),
                section('Model', false, ui.sourceSelect, ui.modelLine, ui.progress, ui.webllmBox, ui.serverBox),
                section('Reference doc', false, ui.docName, ui.docText, ui.docInfo),
                el('div', { class: 'gen-block gen-row' }, ui.generate, ui.cancel, ui.status),
                section('Candidates', true, ui.candidates),
                section('Failures', true, ui.verdict, ui.failures, ui.note, el('div', { class: 'gen-row' }, ui.refine)),
                ui.schemaSection = section('Schema (optional)', false, ui.schemaLine, el('div', { class: 'gen-row' }, ui.infer, ui.unbind)),
                el('div', { class: 'gen-block' }, el('div', { class: 'gen-row' }, ui.save, ui.copy), ui.saveWhy),
            );
            this.ui = ui;
        }

        /**
         * loadingLabel names the model loading: the runner's model id, and
         * for the panel's own model the window it asks for and its cost.
         */
        loadingLabel() {
            const r = this.loadingRunner;
            if (!r || r.modelId === MODEL.id) {
                return `${MODEL.label} with a context window of ${MODEL.contextTokens} tokens (its cache takes ${MODEL.kvCacheText} of GPU memory; if that doesn't fit, it loads with ${MODEL.fallbackContextTokens} tokens)`;
            }
            return r.modelId;
        }

        renderModel() {
            const ui = this.ui;
            const s = this.modelState;
            const server = ui.sourceSelect.value === 'server';
            ui.sourceSelect.disabled = sourceLocked({ modelState: this.modelState, busy: this.busy });
            ui.webllmBox.hidden = server;
            ui.serverBox.hidden = !server;
            // The palette offers a button's action only while it shows.
            ui.serverConnect.hidden = !server;
            if (server) {
                ui.modelButton.hidden = true;
                this.renderServer();
                return;
            }
            ui.modelButton.hidden = s === 'ready' || s === 'loading';
            ui.modelButton.textContent = s === 'failed' ? `Retry download (${MODEL.sizeText})` : `Download model (${MODEL.sizeText})`;
            ui.progress.hidden = s !== 'loading';
            if (s === 'loading' && this.modelProgress) ui.progress.value = String(this.modelProgress.progress || 0);
            ui.modelLine.textContent = s === 'ready' ? `${this.runner.modelId} is loaded with a context window of ${this.contextTokens()} tokens${fallbackText(this.runner)}: Generate adds a model candidate, and a hybrid when the heuristic draft fails gate 1.`
                : s === 'loading' ? `Loading ${this.loadingLabel()}: ${(this.modelProgress && this.modelProgress.text) || ''}`
                    : s === 'failed' ? `The model didn't load: ${(this.modelProgress && this.modelProgress.text) || ''}`
                        : `Optional: ${MODEL.label} runs in this browser. Nothing downloads until you click; it is cached for this site. Without it, the heuristic still runs.`;
        }

        /** renderServer shows the model server's state under Model. */
        renderServer() {
            const ui = this.ui;
            const s = this.modelState;
            const r = this.runner;
            ui.progress.hidden = s !== 'loading';
            if (s === 'loading' && this.modelProgress) ui.progress.value = String(this.modelProgress.progress || 0);
            const busy = s === 'loading' || this.busy;
            ui.serverConnect.disabled = busy;
            ui.serverList.disabled = busy;
            ui.serverConnect.textContent = s === 'ready' ? 'Reconnect' : 'Test connection';
            const off = r && r.leavesMachine ? ` The samples go to ${destination(r)}, off this machine: the sample guard checks them (with the reference doc and the template) first and blocks on findings not accepted, then the panel asks you once for this host. ${GUARD_LIMITS}` : '';
            ui.modelLine.textContent = s === 'ready' && r ? `${r.label} at ${r.baseURL} is connected (${r.contextTokens} tokens of context, ${r.contextFrom}): Generate adds a model candidate, and a hybrid when the heuristic draft fails gate 1. ${thinkingLine(r)}${off}`
                : s === 'loading' ? `Connecting: ${(this.modelProgress && this.modelProgress.text) || ''}`
                    : s === 'failed' ? `Not connected: ${(this.modelProgress && this.modelProgress.text) || ''}`
                        : 'Optional: a model on your own computer (or another you trust) through its OpenAI-compatible API. Nothing is sent until you Generate. Give the base URL and the model, then Test connection. Without it, the heuristic still runs.';
        }

        renderDocInfo() {
            const doc = this.ui.docText.value;
            if (!doc.trim()) {
                this.ui.docInfo.textContent = '';
                return;
            }
            const src = this.source();
            if (src.error) {
                this.ui.docInfo.textContent = `${doc.length} characters.`;
                return;
            }
            // As Generate's model candidate will fit it: the same window and reply budget.
            const contextTokens = this.contextTokens();
            const runner = this.modelState === 'ready' ? this.runner : null;
            let replyTokens = modelReplyTokens(contextTokens);
            let marginTokens;
            if (isLocalRunner(runner)) {
                // A model server's budget scales with its window (#636), by the estimate here.
                marginTokens = estimateMargin(contextTokens);
                const small = fitPrompt(src.samples, { command: src.command, contextTokens, replyTokens: 1, smallest: true, marginTokens });
                const b = localBudget(contextTokens, small.tokens, small.margin, runner.thinking === true, 0);
                replyTokens = b.reply + b.think;
            }
            const fit = fitPrompt(src.samples, { command: src.command, referenceDoc: doc, contextTokens, replyTokens, marginTokens });
            this.ui.docInfo.textContent = !fit.doc.used ? `${doc.length} characters: no room left in the model's context window after the samples and instructions, so it is left out.`
                : fit.doc.cut ? `${doc.length} characters: the first ${fit.doc.chars} fit the model's context window with the samples and instructions.`
                    : `${doc.length} characters: all of it fits the model's context window.`;
        }

        render() {
            if (!this.ui) return;
            const ui = this.ui;
            const lib = this.libraryOpen();
            const entry = this.entry();
            const src = this.source();
            ui.source.textContent = src.error ? src.error
                : lib ? `From parser ${entry.parser.path}: ${src.samples.length} sample${src.samples.length === 1 ? '' : 's'}.`
                    : `From the scratch pad: ${src.samples.length} input${src.samples.length === 1 ? '' : 's'} with text.`;
            ui.unverified.hidden = !!src.error || src.samples.length !== 1;
            ui.newParser.hidden = !lib;
            this.renderModel();
            ui.generate.disabled = this.busy || !!src.error;
            ui.cancel.hidden = !this.busy;
            ui.status.textContent = this.busy ? this.status : '';

            // Candidates: each one's status, the one shown marked, any other loadable.
            const shown = this.current && this.current.candidate;
            ui.candidates.replaceChildren(...this.candidates.map(c => {
                const on = shown === c;
                return el('li', { class: `gen-candidate${on ? ' active' : ''}${c.gate1.passed ? ' pass' : ' fail'}` },
                    el('span', { class: 'gen-candidate-name', text: c.label }),
                    el('span', { class: 'gen-candidate-status', text: statusText(c) }),
                    on ? el('span', { class: 'lib-muted gen-small', text: 'in Template' })
                        : el('button', { class: 'button-secondary gen-load', text: 'Load', disabled: this.busy || !!c.error || undefined, onclick: () => this.loadCandidate(c) }));
            }));
            if (this.candidates.length === 0) ui.candidates.append(el('li', { class: 'lib-muted gen-small', text: 'No candidates yet.' }));

            // The template in Template: its verdict and failures.
            const check = this.current && this.current.check;
            const fresh = check && check.template === this.templateText();
            const rows = fresh ? failureRows(check, this.current.inputOf, this.current.sampleOf) : [];
            ui.verdict.className = 'gen-verdict';
            if (!this.current) {
                ui.verdict.textContent = '';
            } else if (!fresh) {
                ui.verdict.textContent = 'Checking the edited template…';
            } else if (check.error) {
                ui.verdict.textContent = `Not checked: ${check.error}`;
                ui.verdict.classList.add('fail');
            } else if (GC.failsToCompile(check)) {
                ui.verdict.textContent = 'The template doesn\'t compile: see the failure below.' + (check.template !== this.baseline ? ' (edited by hand)' : '');
                ui.verdict.classList.add('fail');
            } else {
                const g2 = check.gate2 ? (check.gate2.passed ? ', gate 2 passes' : `, gate 2 fails (${check.gate2.failures.length})`) : '';
                ui.verdict.textContent = (check.gate1.passed ? 'Gate 1 passes' : `Gate 1 fails (${check.gate1.failures.length})`) + g2 + `: ${check.unmatched} unmatched line${check.unmatched === 1 ? '' : 's'}.` +
                    (check.template !== this.baseline ? ' (edited by hand)' : '');
                ui.verdict.classList.add(check.gate1.passed && (!check.gate2 || check.gate2.passed) ? 'pass' : 'fail');
            }
            ui.failures.replaceChildren(...rows.map(r => el('li', {},
                el('button', {
                    class: 'gen-failure', title: r.line ? `Show ${r.input} line ${r.line}` : r.templateLine ? `Show template line ${r.templateLine}` : '',
                    onclick: () => this.goTo(r),
                }, el('span', { class: 'gen-failure-rule', text: `${r.gate === 2 ? 'gate 2 ' : ''}${r.rule}` }), el('span', { text: ` ${r.message}` }),
                el('span', { class: 'lib-muted', text: r.line ? ` — ${r.input} ${r.line}` : r.templateLine ? ` — template line ${r.templateLine}` : '' })))));
            const canRefine = this.modelState === 'ready';
            ui.refine.disabled = this.busy || !canRefine || !this.current;
            ui.refine.title = canRefine ? 'Send the current failures and your note to the model' : 'Refining needs the model: download it under Model. Or edit the template by hand.';
            ui.note.disabled = !canRefine;

            // Schema.
            const fileSchema = entry && entry.schema;
            const sc = this.schemaCheck;
            const scText = !sc ? ''
                : sc.template !== this.templateText() ? ' Template has changed since gate 2 ran on it.'
                    : sc.error ? ` Gate 2 didn't run: ${sc.error}.`
                        : sc.gate2 && sc.gate2.passed ? ' Gate 2 passes on the open template.'
                            : ` Gate 2 fails on the open template (${(sc.gate2 && sc.gate2.failures.length) || 0}).`;
            ui.schemaLine.textContent = src.multi && this.schema ? `Bound: ${this.schema.module}. Library mode's verdict checks it, and Save parser writes it as schema.yang with the template.`
                : src.multi ? (fileSchema ? 'The parser has a schema.yang: gate 2 runs against it. Infer schema derives a new one from the template and every sample set; Save parser saves it.'
                    : 'No schema: only gate 1 runs. Infer schema derives one from the template and every sample set and binds it; Save parser saves it.')
                : lib && this.schema && !this.generatedShown() ? `Bound: ${this.schema.module}.${scText} Library mode's verdict checks it, and its Save parser writes it as schema.yang with the open template; Save here needs a template this panel generated.`
                : lib && this.schema ? `Bound: ${this.schema.module} (gate 2 runs on every sample). Save here, or library mode's Save parser, writes it as schema.yang.`
                : this.schema && !this.generatedShown() ? `Bound: ${this.schema.module}, for gate 2 feedback only.${scText}`
                : this.schema ? `Bound: ${this.schema.module} (gate 2 runs on every sample).`
                : fileSchema ? `The parser has a schema.yang: gate 2 runs against it. Infer schema replaces it on Save.`
                    : 'No schema: only gate 1 runs. Infer schema derives one from the template and samples and binds it (gate 2).';
            ui.infer.disabled = this.busy || (!!src.error && !src.multi);
            ui.unbind.hidden = !this.schema;
            ui.unbind.disabled = this.busy;

            // Save (library) or copy (scratch pad).
            const st = this.saveState();
            ui.save.hidden = !lib;
            ui.save.disabled = !st.enabled;
            ui.save.title = st.enabled ? 'Write the template as a generated, unapproved parser; a person then approves it' : st.reason;
            ui.copy.disabled = !this.templateText().trim();
            ui.saveWhy.textContent = src.multi ? 'Generate is off on a multi-input parser; save the template and a bound schema with library mode\'s Save parser.'
                : lib ? (st.enabled ? 'Saves a generated parser, unapproved until a person approves it.' : st.reason)
                : 'The scratch pad has no save: copy the template.';
            this.renderDocInfo();
        }
    }

    const api = {
        MODEL,
        LOCAL,
        localBudget,
        budgetText,
        thinkingText,
        emptyReplyText,
        thinkingLine,
        CHARS_PER_TOKEN,
        estimateTokens,
        messagesTokens,
        cutReferenceDoc,
        fitPrompt,
        fitPromptCounted,
        replyTokensFor,
        BIG_CONTEXT_TOKENS,
        shapeText,
        candidateLabel,
        offMachineCheck,
        offMachineConfirmText,
        sendKey,
        sendKinds,
        createRunnerSlot,
        createSendConfirmer,
        sourceLocked,
        trimWarning,
        windowFull,
        promptTooLong,
        estimateMargin,
        GUARD_LIMITS,
        serverSettings,
        hasUnclosedGroup,
        CUT_OFF,
        generateCandidates,
        refineCandidate,
        saveState,
        multiInputNote,
        replaceWarning,
        failureRows,
        scratchSamples,
        rowTarget,
        provenanceFor,
        statusText,
        GeneratePanel: typeof document !== 'undefined' ? GeneratePanel : undefined,
    };
    if (node) {
        module.exports = api;
    } else {
        root.EditorGenerate = api;
    }
})(typeof window !== 'undefined' ? window : this);
