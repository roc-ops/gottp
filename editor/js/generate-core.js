/**
 * Generation core for the Generate panel: everything that proposes a TTP
 * template for a parser's samples, with no DOM and no model calls.
 *
 * - heuristicTemplate(samples): a deterministic template built from every
 *   sample, written to the generated-template rules (groups only, inside
 *   the template allowlist; ignored lines in a void group of literal and
 *   separator lines with {{ _start_ }}; no catch-all capture; every
 *   digit-bearing token on a data line captured, or a word with a letter
 *   written as literal text on a line that matches it on two or more sample
 *   lines (gate 1's literal exception, #540); exclude("<literal>") only
 *   to drop a fake header record, two at most on one capture (#590); no
 *   sample line matched by lines of two groups where a last check of
 *   every line against every sample line can prevent it (#521); sample
 *   text never written where it reads as template syntax: "&", "<" and ">" as entities, and a word holding
 *   "{{" or "}}" captured, or ignore()d on a void line; under allowlist
 *   version 4, lookup() with add_field of a legend the void group
 *   ignores, and <vars> regexes read by re("NAME"), #561). With
 *   opts.explain, a <doc> of fixed-text notes about its choices comes
 *   first (explainNotes, #562).
 * - checkCandidate(engine, source, template, opts): gate 1 (and gate 2 when
 *   a schema is given) from the engine itself (engineCheck and engineParse
 *   of js/wasm-bridge.js), never a re-implementation of the gates.
 * - rankCandidates(results): best candidate first.
 * - buildMessages, buildFeedback, extractTemplate: the model-facing text.
 *   The ModelRunner interface is documented below; js/generate-webllm.js
 *   implements it with WebLLM, and js/generate-openai.js with a model
 *   server's OpenAI-compatible API (#608).
 * - buildProvenance, referenceDocHash: the provenance a generated parser
 *   records (docs/PARSER_LIBRARY.md, manifest.yaml).
 *
 * Loaded as a plain script in the editor (the global GenerateCore) and as a
 * CommonJS module by editor/test/generate-core.test.js.
 */
(function (root) {
    'use strict';

    /** The version of this generator (heuristic and prompt), for provenance. */
    // 2: sample text that reads as template syntax is never literal (#493).
    // 3: tag-like text is escaped literal text (#499).
    // 4: stacked table headers and statement names from their segment (#508).
    // 5: bounded time (#523); one group per headerless table (#520); no
    //    catch-all or shared lines (#521); allowlisted exclude() only, and
    //    repeated values kept (#522).
    // 6: padded "label   :value" lines and records of them (#509).
    // 7: tables sliced at their header's cells, with values with spaces
    //    and empty cells (#513); key=value rows, and header-less columns
    //    named by their values (#519).
    // 8: several "label: value" pairs on one line, quoted values, and the
    //    lines of a repeated block in its group (#517); labels right-aligned
    //    on their colon at one level, and tables under a "Label:" line (#515).
    // 9: date-times and durations as one value (#514), counter sentences
    //    named by segment and unit (#516), digit-free lines that vary as
    //    data (#518).
    // 12: allowlist version 4 (#561): a code column reads a lookup built
    //    from the legend the void group ignores, and an optional MAC is a
    //    <vars> regex with its alternation.
    // 13: with opts.explain, a <doc> of fixed-text notes about its choices
    //    at the top (allowlist version 4, #562).
    // 14: legend lines (two or more "KEY - meaning" entries, and the
    //    one-entry lines of their legend) are the void group's, never data
    //    rows, so no data group reads a legend and no lookup is put on one
    //    (#576). A labelled line alone among padded label : value lines, or
    //    whose keys change meaning under its label, is data, not a legend;
    //    a key with two meanings on any ignored line reads no table; no
    //    lookup on a column whose value starts a legend's two-word key.
    // 15: a last check of every line against every sample line (#521): a
    //    line that matches another group's sample line is narrowed (also
    //    a digit-bearing word), given exclude()s (several on one capture,
    //    #590; never a word that is a value, nor on a labelled capture),
    //    or left out when another line reads its lines (the more general
    //    copy kept, #592 review); a value
    //    the void group was given goes back to the data line that reads
    //    it; a line with no anchor and no typed capture is typed from its
    //    values (their shape, else the class of their characters).
    // 16: a run of headerless table rows at one indent, whatever their
    //    shapes, is one list group with a line per shape (#520), and rows
    //    with a right-aligned first column are a table (#513); the
    //    check of version 15 runs on those groups.
    // 17: key=value flags hold no `=`; brackets and commas glued alike to
    //    every value of a header-less column are literal text; a title
    //    between separators is no header; names by kind (IPv6, prefix,
    //    `age` for durations, `interface` only for an interface shape)
    //    (#519).
    // 18: two labels right-aligned on their colon are one level, not a
    //    section, when their columns show the indent is padding (#515).
    // 19: rows under a header get the kind check (#594): a row of another
    //    sample is judged by its cells' header names, and a line that
    //    misreads a row reads no digit where its column holds none; a
    //    sentence after a row is no row (a row whose first word holds a
    //    digit, or looks like the rows' first words, is no sentence); a
    //    header over right-aligned numbers is one table at any indent
    //    when its words are the same.
    // 20: data lines with no digit are data (#518): dot-leader "label....
    //    value" lines (four dots or more), digit-free rows and statement
    //    values, and families of lines whose differing start is a value in
    //    one role (never a constant label phrase), the start one value
    //    named from its label; a sentence heads no table; a statement's
    //    value is named from its whole lead and never swallows a header
    //    or a comma tail. Review 2: a family's start differs at one place
    //    in two records (not a title over a table, not a label and a
    //    number, not a phrase of plain words); no value holds the next
    //    "label: value" pair or a legend; a record missing its start line
    //    is no repeating line.
    // 21: older follow-ups (#557, #560): only a number or a word with a
    //    digit is named from the words after it, up to a capitalised
    //    value word, an all-caps word after the first or a slash word that
    //    is no unit (a prefix with no word is named prefix); a bracketed
    //    number with only a unit takes the label before the bracket; a
    //    month-name date-time reads its year before or after its clock; a
    //    log line led by a clock among a table's rows (or left of them) is
    //    a line of its own; repeated sub-headers one space left of their
    //    block are sections, not slips; list group names are English
    //    plurals; a template line of one-word parts is matched without
    //    recursion.
    // 22: lines of several "label : value" pairs (#601): a padded line's
    //    pairs are each a field, read up to the gap before the next label,
    //    a line per form when the pairs differ, a later label a field per
    //    line it comes on unless it leads a line of its own in no record
    //    that has both; no value of a line of pairs holds a label; items
    //    after a label with no value are read item by item, a list of
    //    numbered "name: (1)value" items is one value in the list's own
    //    shape; a label glued to the block's
    //    colon column joins the padded block. One line repeating in a
    //    record is a list again (sub-blocks repeating under the start line
    //    are not: review 1 of #602); a line once before a run of records
    //    leaves a line repeating among them to the records; word-led
    //    single-spaced rows whose words follow their first word are
    //    statements, not a header-less table; a word between two values
    //    beside a list is literal; words of varying count before one
    //    "label:" tail are one value.
    // 23: a code column (#605): rows led by a code made of the legend's
    //    keys, of any width ("C", "S*", "O IA", "O*E2"), are one list group
    //    with a line per shape, the code one capture reading the legend,
    //    "[a/b]" two glued numbers (distance, metric), next-hop lines
    //    (or comments) under a row a child list group and summary lines among the rows
    //    a flat list group of their own (the mask kept), one field name one
    //    column; a statement's value led by an address or number on some
    //    lines and words on others is a line of each. The check of version
    //    15 leaves out a second group's copy of lines that a start line
    //    beside it (same parent, or top level) reads with every value, in
    //    a record of the line's own (the
    //    double matches it kept: two copies of one table's rows), when that
    //    leaves no sample line read by two groups and none unread.
    // 24: tables drawn with "|" borders are read cell by cell where they
    //    stand, in their section's records (#600.4, #513): rows placed by
    //    their cell count, columns named from the header words over them,
    //    a line per way a row's cells sit between the borders (a row that
    //    sits otherwise, or of another cell count, is unmatched, not read
    //    a column off); a two-column table of labels under no header or a
    //    Parameter/Value one is label: value lines. A section led by an
    //    interface name, address, prefix or MAC is named by its kind, not
    //    sections_N (#560).
    // 28: header tables that passed gate 1 with wrong values (#557 1c/P1,
    //    #600 items 4 and 6): a second header right under a table's rows
    //    heads its own rows (secondHeader); two headers of one first word
    //    and word count in one occurrence are two tables (headerSplits); a
    //    mark glued before some rows' first value is a flag of its own
    //    (markFlags).
    // 29: fixed-width tables that passed gate 1 with values under
    //    another column's name (#693, #694 e4, #692): a header takes
    //    another's names by place only with one cell renamed (renamesInPlace);
    //    headers of other names are a group each, whose lines never stand
    //    in for each other's and whose rows the other's lines can read are
    //    in doubt (splitDoubts); a "~" rule run marks a column.
    // 30: label lines and sections that passed gate 1 with wrong values
    //    (#601 item 8, #687): an ACL rule's action, protocol, "any" and
    //    "seq" name none of its values, and the whole number by its action
    //    is its sequence (aclRule); a dot-leader label may hold words with a
    //    digit after its first ("State of 802.11b Network....", DOT_KV_DIGIT;
    //    not a last word that varies, undoDigitLabels);
    //    a section goes on past one blank line only where every section
    //    of its start does, into lines led by the same word, up to the next
    //    one (markGoesOn); and inside a section a dot-leader label line with
    //    no lines under it joins the sub-section its label starts
    //    elsewhere.
    // 31: values that passed gate 1 under another column's name or with
    //    fields named from values (#763, #770 items 1, 3, 4): a header
    //    cell renamed by place only to a near-synonym (nearSynonyms:
    //    a shared word and no other content word, or an abbreviation; no
    //    word that says a side apart),
    //    and "less said" never drops such a word ("port" for "Remote
    //    Port"); an unframed "|" header row heads its rows; a dot-leader
    //    label may start with a word of letters, digits and letters
    //    ("I2C Bus ...."); a protocol name the same on every line is text
    //    (FAMILY_WORD, "IPv6 access list"); a list's name after its
    //    keyword is a value (NAMED_LIST, "ip prefix-list EDGE:"), and a
    //    ":" glued to every value of a capture is text after it.
    // 32: header cells that share only "No" or "ID" ("Seq No" and "Ack
    //    No", "RingNo" and "BridgeNo") are no near-synonyms, nor a
    //    consonant abbreviation one letter short ("Prts" and "Parts"),
    //    #775, nor a two-letter one ("Rt"); under a framed "|" header, a
    //    row group after a frame line led by a row of capitalised words
    //    is rows, not a header, when one of its cells is a value of its
    //    column in another row.
    // 33: a variable named after a TTP function or indicator gets a
    //    "_value" suffix ("default_value", "chain_value", #780).
    // 34: header cells that only share a stem ("State" and "Stats",
    //    "Policy" and "Police"), are two forms of one word ("Prefix" and
    //    "Prefixes", "Drop" and "Dropped"), or one is a cut-short word on
    //    no list ("Stat" and "Status", "Int" and "Interface") are no
    //    near-synonyms (#786); a known short form still is (SHORT_FORM:
    //    "Proto", "Addr", "Intf", "State" for "Status").
    // 35: a header cell that adds a word to another ("Prefix" and "Prefix
    //    Len", "Mask" and "Mask-Len") is another column: a line of one
    //    never reads the other's rows with less said, only a unit or a
    //    near-synonym added is (#792); a consonant short form is one only
    //    on a known list (CONSONANT_FORM: "Dplx", "Pkts", "Cnt"; not
    //    "Mdl" for "Module", "Rts" for "Rates"), and "Pri", "Rem", "Cur"
    //    and "Next" are in no side-word family (#793).
    // 37: a header exclude on a capture of one word of a character class
    //    (or a word holding a letter or a digit), or a table cell of such
    //    words, drops the whole header value only
    //    (#688): the capture reads a <vars> regex of its pattern's values
    //    other than the header's (NOT_PORT), so an unseen "Portal" or
    //    "Public Key" is read; exclude() stays on other captures, and for
    //    a value of more than four words or 40 characters.
    // 40: a "|" table's first row of numbers ("| 1 | 2 |", "| Slot | 1 |
    //    2 |"), under a top frame (or over a markdown rule) and over one
    //    rule jointed at its "|", is its header (n_1, n_2), kept off the
    //    rows by a whole-word exclude; left unmatched when the same rule
    //    runs between the rows below, or no column can keep it off (#810).
    // 41: a numbered header's void line is exact ({{ _start_ | _exact_
    //    }}), reading only its own digits, and an all-number header's
    //    rows are kept off by a column that reads no number: an unseen
    //    row of numbers ("| 1 | 5 |") is left unmatched, never ignored
    //    (#820).
    // 42: two lines of a header table that read each other's rows a
    //    column off ("RX-PKTS  MTU  TX-PKTS": one line of RX and MTU, one
    //    of MTU and TX) leave those rows in doubt, and two sparse partner
    //    columns (each filled where the other is empty) get no optional
    //    cell: a row's line has exactly the partners it fills, the split
    //    lines are judged with kinds set aside, and a line holding some
    //    of the partners between its ends but not all is in doubt (#815).
    // 47: under allowlist version 6 (opts.allowlistVersion, the engine's
    //    latest in the Generate panel and heuristic_draft), a table header
    //    cell that exclude("<first word>") kept off a capture of several
    //    words is notequal("<the whole cell>"), so an unseen value holding
    //    the word ("Model 9 Clock") is read; templates under version 5 or
    //    older are unchanged (#889).
    // 48: a "|" header of numbers that aren't bare ("1G", "1/1", "-1",
    //    "-1" named minus_1) or stacked is the header; the guard column
    //    reads no signed number (a <vars> regex, NO_NUMBER); a mark
    //    glued to a header-less table's first value is its own flag
    //    field, as under a header; with the simulation budget out, the
    //    rows of a table that needed pins are in doubt (#825, #878).
    // 49: a cell of single-spaced words is one cell only where position
    //    proves its column (edges, right-aligned header end, dash rule,
    //    next header's start), else its row is in doubt (#816); a name
    //    running under the next header puts its row in doubt; hidden
    //    columns under plain-word names are pinned or failed; a table
    //    whose samples start with one-word rows is recognised, its
    //    one-word rows read by the value line outside it; a pinned
    //    table whose lines read rows of disjoint word counts stays one
    //    group (#875).
    // 50: "|" tables of one indent and cell count under different
    //    headers, or beside a header-only one of theirs, leave their
    //    rows unmatched whatever their values; a row in a header's
    //    place (block start, after a table break) is no value of a
    //    header's column, unless it may be a data row: then loud (#813).
    // 52: a "|" row over its own "|---|" or "+===+" rule with a
    //    capitalized row under it is in doubt (loud), not read as a row,
    //    and same-width tables beside it are loud too; a marked row beside
    //    an unmarked one is a row, not a section over it (#916, #918).
    // 53: a table's one-word rows (a lead row of one sample of many, or
    //    one sharing its word with the row next to it, too) are records
    //    of their own word, by position only, in a list group of their
    //    own; a forced cut proves
    //    no column edge; a line read as data whose word starts all start
    //    words in every line of the block under it, which no data line
    //    reads, is in doubt; "\r\r\n" is one line break (#917, #919).
    // 54: a "|" header over its own "|---|" or "+===+" rule, blank
    //    lines, then rows at its "|" positions: its rows, the header
    //    proven, when the header is in every sample of two or more; in
    //    one sample, in doubt: loud (#942, #949); a marked row beside an
    //    unmarked one stays in its run of table rows (#916).
    // 55: a line in a "|" header's place over a rule the block uses again
    //    (framed tables drawn back to back, a total by a rule) is in
    //    doubt, not a headerless table's row; a header with no rows of
    //    its own beside unmatched rows of its width is a header-only table
    //    for the tables beside it (#944). A row right under its header's
    //    rule, or under a frame drawn as an earlier header's "+===+" or
    //    markdown rule, is in no header's place. A header printed again
    //    after a page break reads as a row only where that header is read
    //    as one table's elsewhere and no other table of its width is
    //    beside it; else it is in doubt, loud (#955).
    // 56: "+1" and "-1.5" cells are number cells of a "|"
    //    numbered header ("plus_1", "minus_1_5"); a numbered header over
    //    a "|===|" rule, or a "|---|" rule with a joint per "|" of the row
    //    wherever its joints stand, heads (#922 items 1, 2); over a rule
    //    whose joints are not the row's, its rows are in doubt. Lines of a
    //    table that each read another line's rows are in doubt (#916).
    //    A rule's joints count against the row's "|" only, never a "+"
    //    in a cell. No such newly taken header is taken where a row of
    //    one's indent and width outside its block, in any sample, is read
    //    by no table (the input reads as at 55); lines of its block it leaves
    //    unmatched are in doubt in every sample.
    // 57: in a sample laid out with spaces, a tab after a line's first
    //    word is read at its 8-column stop, as the engine's column()
    //    reads it (not in a paragraph of one indent width written two
    //    ways), and the columns of a table indented with a tab under a
    //    header indented with spaces or none count the tab by its width
    //    (tabIndented) (#925). Only when every line so read is a line of
    //    a table with a header, and one with a tab in its indent of a
    //    tabIndented table; else the template, its doubts and gate 1 are
    //    those of 56 (heuristicTemplate).
    // 59: rows set in the table's columns that a group with no header
    //    reads under two columns of the header above in one paragraph, and rows with empty cells a
    //    one-record group joins with other lines (rows on both sides), are
    //    in doubt (strayDoubts, sparseDoubts) (#966, #923). Doubts only:
    //    the template is that of 58.
    // 60: a key=value table's key with a digit ("l2mtu=") is literal text
    //    on an _exact_ line where every line holding it reads two or more
    //    rows and gate 1 accepts its digits as literal (each word with a
    //    digit has a letter and is not a MAC or 0x number), not a
    //    <name>_key capture (eqGroup) (#519). Only those
    //    lines change; else the template is that of 59.
    // 61: key=value rows (#984): a key= token is layout, not cell text. A
    //    row of one pair joins the key=value table of its run at its
    //    indent where a row of several has its key and each key of those
    //    rows is on two rows or more, and its words before the first
    //    key= keep the run's index/flags reading (rows of one pair each, two or more
    //    at one indent, are a table; not under a header with a word over
    //    each word of every row) (joinOnePairs); key=value rows with at
    //    most one word before their first key= take no
    //    header line, unless the
    //    header has a word over each of their words (eqHeaderless); a
    //    key=value line of rows with no digit is kept, not left to the
    //    void group (keyAnchored); a line of joined rows of one pair that
    //    exact lines would leave in part to the void group is kept
    //    (guardCatchAll), so gate 1 fails it by its catch-all value; in an
    //    exact line, the key of such a row of one value word stays literal
    //    text (descr={{ descr }}); a joined row whose exact line would
    //    capture its key= word in a value (descr=lab rack 7) keeps the
    //    joined line too. On a line that joins rows of one pair, the
    //    flags take exactly the one word count those rows hold there
    //    (eqLayout), so an unseen row with one more is unmatched, as on
    //    60; where rows of one key hold different counts, at any indent,
    //    in one line or across lines, groups or samples, the build is
    //    60's (kvClash, kvCounts); so is it where a joined row's words
    //    before its key would take the first key= word of an unseen row
    //    with the keys of another row and none of its words, or where a
    //    joined line's index is not typed an integer ("3." with "4.": an
    //    unseen row's first key= word could read as it); and wherever the
    //    readings leave to the void group a key=value row 60's build reads,
    //    the build is 60's (kvVoided, heuristicOnce);
    //    a line of rows of several pairs keeps open flags (where a join and
    //    such a line are both in the build, in any group or sample, it is
    //    60's: kvOpen, kvJoin, kvClash). None of these where a sample holds a
    //    row of one pair that joins no table, a lone key=value line, or a
    //    value holding "=" (kvOff); nor where a join
    //    would change the line, names, types or index/flags reading of a
    //    row it does not touch, or leaves a key=value group where a line
    //    could take a row with fewer words before its first key= (its keys
    //    end the row's, which has more) or a word there holds "=", or such
    //    words are an index on some rows and not on others, in any sample
    //    or run (with or without a joined row: digit-free rows kept by
    //    keyAnchored count), or a joined row with a word before its key=, or a key
    //    captured as <name>_key, has a value capture of several words on
    //    its line (it would run to the end of the line), or rows
    //    under one header line take it in one place and
    //    refuse it in another (eqGroup, eqHeaderless, kvClash: the build
    //    is made again with kvOff). The readings are used only by
    //    heuristicCandidate, where 60's template and the new one both
    //    pass gate 1 on the same samples and the new one's output holds
    //    no key= word of the samples (any EQ_KEY key) in a value (else 60's is the
    //    candidate, byte for byte); heuristicTemplate alone builds 60's. Else the template is that
    //    of 60.
    // 62: a field of a group with a sample value with a leading zero
    //    (`0800`, `-07`; a lone 0 is none) has no to_int: its pattern
    //    stays, so the value keeps its text (#991, keepZeros). Else the
    //    template is that of 61.
    // 63: a row under a header and a dash rule line (most often one read
    //    as a section, with deeper lines under it) is in doubt where its
    //    line puts two captures in one dash run under a one-word header
    //    cell, or a literal word in a run where another line of its group
    //    captures, or is a full row reading a run as literal words only
    //    where another full row of its group in the block does too
    //    (ruleDoubts, #770). Doubts only: the template is that of 62.
    // 64: the rule line of 63 may be runs of "=", and its runs may be
    //    split by a "+" (`----+------`, the "+" in no column) (#1002).
    //    Doubts only: the template is that of 63.
    // 65: a section goes on past one blank line into deeper data lines
    //    whose run ends at the next section of its start, whatever the
    //    other sections of that start do (#769): a footer comes after the
    //    last section. That next section must be laid out as the one going
    //    on (its first deeper line at the same indent, with the same label,
    //    or not a label line where that one isn't; no words compared), and
    //    must not be the last of its start in the sample: a "Slot summary"
    //    block over "  Status: 1 failed" can't be told from a last section,
    //    and the run may be an indented footer above it (reviews r1006a,
    //    r1006b). Only where no section of the start has deeper lines past
    //    a blank line that don't; a lone section, or the last one, goes on
    //    only as in 30 (goesOnToNext).
    // 66: under a header with a rule line of "-" (or "~") runs, a chunk
    //    wholly inside the run of the cell before it, one header cell over
    //    the run, joins that cell ("Thu Oct  6 17:00:07 2016"): one value
    //    per run, not one pushed to the next column (#1009). A line with a
    //    digit right over a rule line of runs, each word inside one run, a
    //    word over each, not after a data line and over an aligned row, is
    //    a header when one header cell sits over each run and a row under
    //    it holds two words inside one run. Under a "-" rule, rows at
    //    other indents whose first words end in one place and whose words
    //    sit inside runs stay rows of the table (never a line over a rule
    //    line, and only when those rows run to the table's end). Under a rule with "="
    //    runs, a two-word header cell over one run whose rows' second
    //    chunks start and end in different places is not split, and rows
    //    with two chunks in that run are in doubt: loud, not read (not
    //    where the run holds words of another header cell too). Review
    //    (#1015): a header made one by its rule keeps all its words for
    //    slicing, digits or not ("Uptime7  State  Count4"); a run where
    //    the rows show a column edge (first chunks ending in other places,
    //    the next in one place) joins nothing, and is split at a header
    //    word starting at that edge; a row with its first cell empty joins
    //    nothing; each run is a column, two runs one space apart too
    //    (layout can't tell "Tx Bytes" over "-- ------------" from "Port
    //    Vlan" over "---- ----", r1015b); under a "-" or "~" rule, a line over
    //    the same rule line (the same marks) indented more than the row before it ends the rows, and is
    //    the header again, heading the rows under it, when it is the
    //    header's copy; a row before a rule of other runs stays a row; two
    //    words one space apart over one run, the first's end varying and
    //    the next's start fixed, join nothing; a row with its first cell
    //    empty, alone in its table, stays in doubt; a line of values
    //    joined under their runs that also matches a line its group was
    //    not made from (another sample's row) leaves its rows in doubt.
    // 67: a rule line of "=" runs under a header marks its columns as one
    //    of "-" or "~" runs does (headerSpans), when every run of the rule
    //    is of "=" (#692): "Time Stamp" over "==========" is one column.
    //    A rule mixing "=" and "-" runs is still no column rule, nor is
    //    one over rows that end before their block does (a row pushed out
    //    of the table, eqClosed), nor one whose runs don't pair with the
    //    header's words (eqPaired, review r1008a), nor one with a row
    //    value under no run, nor one built across padding or of more
    //    than one word that starts outside every run (reviews r1008c,
    //    r1008d and r1008e). Tables under one header over
    //    "=" rules take the reading together (poolEqRules).
    const GENERATOR_VERSION = 'generate-core/68';

    // ------------------------------------------------------------ samples

    const SAMPLE_NAME = /^[a-z0-9][a-z0-9._-]*$/;

    /**
     * normalizeSamples accepts a string, an array of strings, or an array of
     * {name, text, expect_empty} and returns [{name, text, expect_empty}]
     * with valid, distinct sample names (a lowercase letter or digit, then
     * lowercase letters, digits, ".", "_" or "-"). A name that isn't valid
     * is cleaned, and one left empty or already taken becomes sample-<n>.
     */
    function normalizeSamples(samples) {
        if (typeof samples === 'string') {
            samples = [samples];
        }
        const used = new Set();
        return (samples || []).map((s, i) => {
            const obj = typeof s === 'string' ? { text: s } : s || {};
            let name = String(obj.name || '').toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^[^a-z0-9]+/, '');
            if (!SAMPLE_NAME.test(name) || used.has(name)) {
                let n = i + 1;
                while (used.has(`sample-${n}`)) {
                    n++;
                }
                name = `sample-${n}`;
            }
            used.add(name);
            return { name, text: String(obj.text || ''), expect_empty: !!obj.expect_empty };
        });
    }

    function splitLines(text) {
        // (A run of "\r" before a "\n" ends one line, as in the engine,
        // which splits on "\n" only: lines that all end "\r\r\n" are
        // rows of one table, not rows each with a blank line after it,
        // #919 item 3. A lone "\r" still ends a line, #694.)
        const lines = text.replace(/\r+\n|\r/g, '\n').split('\n');
        if (lines.length > 0 && lines[lines.length - 1] === '') {
            lines.pop();
        }
        return lines;
    }

    // ------------------------------------------------------------- tokens

    const IPV4 = /^(?:\d{1,3}\.){3}\d{1,3}$/;
    const PREFIX4 = /^(?:\d{1,3}\.){3}\d{1,3}\/\d{1,2}$/;
    const MAC = /^(?:[0-9a-f]{2}([:.-])(?:[0-9a-f]{2}\1){4}[0-9a-f]{2}|[0-9a-f]{4}([:.-])[0-9a-f]{4}\2[0-9a-f]{4})$/i;

    /** tokType is a token's value type: int, sint, float, ip, prefix, mac, digit (any other digit-bearing token) or word. */
    function tokType(t) {
        if (/^\d+$/.test(t)) return 'int';
        if (/^-\d+$/.test(t)) return 'sint';
        if (/^-?\d+\.\d+$/.test(t)) return 'float';
        if (IPV4.test(t)) return 'ip';
        if (PREFIX4.test(t)) return 'prefix';
        if (MAC.test(t)) return 'mac';
        if (/\d/.test(t)) return 'digit';
        return 'word';
    }

    /** colType merges the types of a column's values. */
    function colType(types) {
        const set = new Set(types);
        const only = (...ok) => [...set].every(t => ok.includes(t));
        if (set.size === 0) return 'word';
        if (only('int')) return 'int';
        if (only('int', 'sint')) return 'sint';
        if (only('int', 'sint', 'float') && set.has('float')) return 'float';
        if (only('ip')) return 'ip';
        if (only('prefix')) return 'prefix';
        if (only('mac')) return 'mac';
        if ([...set].every(t => t !== 'word')) return 'digit';
        return 'word';
    }

    // The capture each column type gets. Typed patterns keep a header line
    // from matching a data row; re() needs a digit for digit-bearing values.
    const CAPTURE = {
        int: ' | DIGIT | to_int',
        sint: ' | re("-?\\\\d+") | to_int',
        float: ' | re("-?\\\\d+(?:\\\\.\\\\d+)?") | to_float',
        ip: ' | IP',
        prefix: ' | PREFIX',
        mac: ' | MAC',
        digit: ' | re("\\\\S*\\\\d\\\\S*")',
        word: '',
        phrase: ' | ORPHRASE',
        // A table cell (#513): words one space apart, as many as there are.
        // Greedy, so a cell ends where two or more spaces end it, not at its
        // first word as the lazy ORPHRASE does.
        cell: ' | re("\\\\S+(?: \\\\S+)*")',
        // A table cell that overflowed into the next one (#513): words with
        // any spaces between them, as many as there are.
        wide: ' | re("\\\\S+(?: +\\\\S+)*")',
        // A key=value value (#519): words up to the next key= (a word with
        // "=" in it).
        kv: ' | re("\\\\S+(?: +[^\\\\s=]+)*")',
        // A quoted value (#517), between its quotes (literal text around
        // it): anything but a quote, spaces included, or nothing.
        quoted: ' | re("[^\\\\x22]*")',
        // A pair's value before a "," or ";" separator (#517): words one
        // space apart, none holding a separator.
        pcell: ' | re("[^\\\\s,;]+(?: [^\\\\s,;]+)*")',
    };
    // The same patterns as JavaScript regexes, to predict which template
    // lines match which sample lines (only to place exclude(); the engine
    // decides).
    const SIM = {
        int: '\\d+',
        sint: '-?\\d+',
        float: '-?\\d+(?:\\.\\d+)?',
        ip: '(?:\\d{1,3}\\.){3}\\d{1,3}',
        prefix: '(?:\\d{1,3}\\.){3}\\d{1,3}/\\d{1,2}',
        mac: '(?:[0-9a-fA-F]{2}[:.-]){5}[0-9a-fA-F]{2}|(?:[0-9a-fA-F]{4}[:.-]){2}[0-9a-fA-F]{4}',
        digit: '\\S*\\d\\S*',
        word: '\\S+',
        phrase: '\\S+(?: \\S+)*',
        cell: '\\S+(?: \\S+)*',
        wide: '\\S+(?: +\\S+)*',
        kv: '\\S+(?: +[^\\s=]+)*',
        quoted: '[^"]*',
        pcell: '[^\\s,;]+(?: [^\\s,;]+)*',
    };
    // An optional capture's pattern (#513): SIM's, but with no "|", which
    // TTP reads as the end of a function even inside re()'s quotes. It has
    // no conversion: to_float fails on the empty string.
    const OPT = Object.assign({}, SIM, { mac: '[0-9a-fA-F]{2,4}(?:[:.-][0-9a-fA-F]{2,4}){2,5}' });
    /** cellRegex is a table cell's pattern of lo to hi words one space apart. */
    function cellRegex([lo, hi], noDigit, noEq, letters, sep = ' ') {
        // (letters: each word holds a letter, #605 review: "PL_10" is one,
        // "10" and "192.0.2.1" are not.)
        const w = letters ? '[^\\s]*[A-Za-z][^\\s]*' : noDigit ? '[^\\s\\d]+' : noEq ? '[^\\s=]+' : '\\S+';
        // (sep: what parts the words, one space, or any spaces in a cell
        // that overflowed, #513.)
        if (hi === Infinity) return `${w}(?:${sep}${w}){${lo - 1},}`;
        if (hi === 1) return w;
        return lo === hi ? `${w}(?:${sep}${w}){${lo - 1}}` : `${w}(?:${sep}${w}){${lo - 1},${hi - 1}}`;
    }
    /** multiWord: a type whose capture spans several words. */
    const multiWord = t => t === 'phrase' || t === 'cell' || t === 'wide' || t === 'kv' || t === 'quoted' || t === 'pcell';

    const RESERVED = new Set(['ignore', 'start', 'end', 'line', 'exact', 'headers', 'set', 'record']);
    const STOPWORDS = new Set(['is', 'are', 'was', 'the', 'a', 'an', 'of', 'for', 'to', 'in', 'on', 'at', 'by', 'with', 'and', 'or', 'as', 'c']);

    /** snake makes a variable or group name: lowercase letters, digits and "_", starting with a letter. */
    function snake(s) {
        let n = String(s).toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '');
        if (!n) return '';
        if (/^\d/.test(n)) n = 'n_' + n;
        if (RESERVED.has(n)) n += '_value';
        return n;
    }

    /**
     * cellName is a table column's name from its header words: snake's,
     * but a "#" with other words beside it says a number (#804), so it
     * stays in the name, as the word "nr": "Port #" is "port_nr", "# Ent"
     * is "nr_ent", never "port" or "ent", another column's name; each "#"
     * is one ("Port ##" is "port_nr_nr", another column than "Port #"). A
     * header word that is "nr" (or "nrnr", "nr2"...) takes one more "nr"
     * ("Port Nr" is "port_nrnr"), so a name word "nr" comes from a "#"
     * only: no "Port No", "Num Ent" or "Port Nr" beside it, in its header
     * or another sample's, shares its name (#804 review). A lone "#"
     * names nothing; a cell of "#" only, two or more, is "nr_nr" (#818).
     */
    function cellName(words) {
        const t = words.join(' ');
        // (A cell of two "#" or more, "# #" or "##", says them: "nr_nr",
        // another column than a lone "#", which names nothing, #818.)
        const marks = (t.match(/#/g) || []).length;
        if (/^[#\s]+$/.test(t) && marks > 1) return Array(marks).fill('nr').join('_');
        if (!/[A-Za-z0-9]/.test(t)) return snake(t);
        const own = t.replace(/[A-Za-z0-9]+/g, w => (/^(?:nr)+\d*$/i.test(w) ? 'nr' + w : w));
        // ("#2" is "nr2", another column than "#", #818.)
        return snake(own.replace(/#(\d+)/g, ' nr$1 ').replace(/#/g, ' nr '));
    }

    /**
     * columnNames gives a table's columns their names from base names
     * (cellName's, or "colN"), a "_<k>" after a name taken. Columns whose
     * "#" names clash in one header ("Port#" and "Port #") are told apart
     * by spelling, in every header of the run: each spelling of that name
     * takes its own "_nr<k>" ("port_nr_nr1" for "Port #", "port_nr_nr2"
     * for "Port#"), which no header word gives (cellName). So no other
     * sample's "Port #" or "Port#" lines up with the wrong one (#804
     * review). The spellings are numbered in sorted order, whatever the
     * samples' order (#818). spells: each column's header words, as
     * written.
     */
    const fromMark = n => /(?:^|_)nr(?:_|$)/.test(n);
    // (Per heuristicTemplate run: clash, name -> Map(spelling -> k); plain,
    // names given with no "_nr<k>"; together, pairs of names, one from a
    // "#", of columns side by side in one header; renamed, such pairs
    // renamesInPlace let one sample's column take from another's.
    // heuristicTemplate builds again when a name in plain clashed later,
    // or a pair renamed turned out to be two columns; order, name ->
    // its spellings sorted, from a build before: their numbers.)
    let markNames = null;
    function columnNames(bases, spells) {
        const count = new Map();
        bases.forEach(b => count.set(b, (count.get(b) || 0) + 1));
        const local = new Map();
        const used = new Set();
        const kOf = (b, sp) => {
            const m = markNames ? markNames.clash : local;
            if (!m.has(b)) m.set(b, new Map());
            const ks = m.get(b);
            const fixed = (markNames && markNames.order.get(b)) || [];
            if (!ks.has(sp)) ks.set(sp, fixed.includes(sp) ? fixed.indexOf(sp) + 1 : fixed.length + [...ks.keys()].filter(x => !fixed.includes(x)).length + 1);
            return ks.get(sp);
        };
        if (markNames) {
            bases.forEach((b, i) => {
                if (count.get(b) > 1 && fromMark(b)) kOf(b, spells[i]);
            });
        }
        const names = bases.map((b, i) => {
            let base = b;
            if (fromMark(b)) {
                if ((markNames && (markNames.clash.has(b) || markNames.order.has(b))) || count.get(b) > 1) base = `${b}_nr${kOf(b, spells[i])}`;
                else if (markNames) markNames.plain.add(b);
            }
            let name = base;
            for (let k = 2; used.has(name); k++) name = `${base}_${k}`;
            used.add(name);
            return name;
        });
        if (markNames) names.forEach(x => names.forEach(y => x !== y && (fromMark(x) || fromMark(y)) && markNames.together.add(`${x}\u0000${y}`)));
        return names;
    }
    const spellOf = words => (words || []).join(' ').toLowerCase();

    /** unitWord: a header word that names a unit (unitIn's): "(kbps)", "Mbps", "[ms]"; never an "x/y" word ("Admin/Oper", "Up/Down", #818 review). */
    const unitWord = w => !w.includes('/') && (/^[([][^)\]]*[)\]]$/.test(w) || UNIT_WORD.test(w));

    /** bareMark: a header word that is "#" only, which names no column of its own. */
    const bareMark = w => /^#+$/.test(w);

    function plural(n) {
        // A name ending in "s" stays as it is (as before: "mac_address");
        // so does a participle ("received", "configured"); a consonant and
        // "y" make "ies"; "sh", "ch" and "x" take "es" after a word's
        // other letters ("matches", but "chs" for a lead "ch") (#560).
        if (n.endsWith('s') || /[a-z][^e]ed$/i.test(n)) return n;
        if (/[^aeiou_]y$/i.test(n)) return n.slice(0, -1) + 'ies';
        if (/(?:[a-z]{2}(?:sh|ch)|[a-z]x)$/i.test(n)) return n + 'es';
        return n + 's';
    }

    // Separator characters gate 1 accepts in ignore("<separator regex>"),
    // without "|", which TTP reads as the end of a function.
    const SEP_CHARS = '-=_~#:/*+.';
    const SEP_LINE = /^[\s\-=_~#:/*+.|]+$/;

    function isSeparatorLine(body) {
        return body.trim() !== '' && SEP_LINE.test(body) && /[-=_~#*+.]/.test(body);
    }

    /** sepRegex turns a separator token into a separator regex ("----" → "-+"), or null. */
    function sepRegex(tok) {
        if (![...tok].every(c => SEP_CHARS.includes(c))) return null;
        let out = '';
        for (let i = 0; i < tok.length;) {
            const c = tok[i];
            let j = i;
            while (j < tok.length && tok[j] === c) j++;
            out += ('*+.'.includes(c) ? '\\\\' + c : c) + '+';
            i = j;
        }
        return out;
    }

    // A label that ends in a name after a list's keyword ("ip prefix-list
    // EDGE:", "route-map CORE-IN:", "IPv4 access list EDGE:", #770 item 4)
    // is no label: the name is a value, and a field named from it
    // (ip_prefix_list_edge) is named from data. The keyword as a device
    // prints it (lower case), and no word of a label after it ("Access
    // list count:", "access-list entries:").
    const NAMED_LIST = /(?:^|\s)(?:prefix-list|access-list|access list|route-map|class-map|policy-map|community-list|as-path-list|object-group)\s+(?!(?:counts?|entries|names?|numbers?|totals?|summary|statistics|stats|types?|ids?|status|state|info|information|hits?|matches|logging|log)$)\S+$/;

    // label : value, label = value: the label has no digit, and a space
    // follows the separator (so "cpu=12%" and "image:flash:/a-1.bin" are
    // values, not labels).
    const KV = /^(\s*)([A-Za-z][A-Za-z ()/_.,'-]*?)\s*([:=])\s+(\S.*)$/;

    // label.... value (#518): a label of words with no digit or dot,
    // padded with a dot leader (four or more dots, glued or after one
    // space, maybe ending in ":") up to its value, which may be empty
    // ("System Contact........").
    const DOT_KV = /^(\s*)([A-Za-z][A-Za-z ()/_,&'-]*?[A-Za-z)'])( ?\.{4,}:?)(?:\s+(\S.*))?\s*$/;
    // (Three dots end a cell cut short: "lobby-ap-north...", a value.)
    // A dot-leader label may hold words with a digit after its first word
    // ("State of 802.11b Network....", "DUMMY Test 1 ....", #601 item 8):
    // read as a row, its leader was a value ("Network....",
    // "1 ................. PASS"). A label word of digits alone stays
    // literal text, so gate 1 reports it (uncaptured-digits): the line
    // fails rather than passes on a wrong value. A first word with a digit
    // ("Gi1/0/1 Status....", a value leading the line) keeps the line as
    // it was, but for one of letters, digits and letters, the digits
    // inside ("I2C Bus Initialization ....", #770 item 3: read as a row,
    // "I2C" was a value named bus_initialization and its result
    // literal); undoDigitLabels takes it back when it varies.
    const DOT_KV_DIGIT = /^(\s*)((?:[A-Za-z][A-Za-z()/_,&'-]*|[A-Za-z]+\d+[A-Za-z]+)(?: [A-Za-z0-9()/_,&'.-]*[A-Za-z0-9)'])*?)( ?\.{4,}:?)(?:\s+(\S.*))?\s*$/;
    const digitLabelOK = label => !/\.\./.test(label);

    /**
     * undoDigitLabels takes back the label reading of dot-leader lines
     * (their leader after a space) whose label holds an address, or whose
     * digits-alone words or last word with a digit change between lines of
     * one shape (reviews of #764), or whose first word with a digit does
     * ("I2C Bus ...." beside "I3C Bus ....", #770 item 3): "Neighbor
     * 192.0.2.1 ........ Up", "Port
     * 1 Status ........ up" beside "Port 2 Status …", "Rx Power 1 .... -2.1"
     * beside "Rx Power 2 …" are rows, those words values, as base read
     * them. A word of letters and digits inside the label ("State of
     * 802.11b Network....") or a leader glued to the word ("Power Supply
     * 1.....", where base read "1....." as the value) keeps the label.
     */
    function undoDigitLabels(all) {
        const words = L => L.kv.label.split(/\s+/);
        // A value word: digits alone, or an address.
        const valueWord = w => /^\d+$/.test(w) || ['ip', 'prefix'].includes(tokType(w));
        const shape = L => `${L.indent}|${words(L).map((w, k, ws) => (valueWord(w) || ((k === 0 || k === ws.length - 1) && /\d/.test(w)) ? '#' : w)).join(' ')}`;
        const groups = new Map();
        const undo = new Set();
        all.flat().forEach(L => {
            if (!L.kv || !L.kv.digitLabel) return;
            // (An address in the label is a value, line or no line beside it.)
            if (words(L).some(w => ['ip', 'prefix'].includes(tokType(w)))) undo.add(L);
            if (!groups.has(shape(L))) groups.set(shape(L), []);
            groups.get(shape(L)).push(L);
        });
        groups.forEach(ls => {
            if (new Set(ls.map(L => L.kv.label)).size >= 2) ls.forEach(L => undo.add(L));
        });
        undo.forEach(L => {
            L.kv = null;
            L.kind = L.hasDigit ? 'data' : 'text';
            L.eq = eqOf(L.tokens);
            if (L.eq) L.kind = 'data';
        });
    }

    // A short leader (one to three dots after a space) after a label of two
    // words or more, the value after it ("System Capabilities - Supported
    // .. Bridge, Router": the leader fills up to the column of the values,
    // review 2 of #518).
    const SHORT_DOT_KV = /^(\s*)([A-Za-z][A-Za-z ()/_,&'-]*? [A-Za-z ()/_,&'-]*?[A-Za-z)'])( \.{1,3}:?)(?:\s+(\S.*))\s*$/;

    function kvOf(body) {
        let d = body.match(DOT_KV) || body.match(SHORT_DOT_KV);
        let digit = false;
        if (!d) {
            const g = body.match(DOT_KV_DIGIT);
            if (g && digitLabelOK(g[2])) {
                d = g;
                digit = true;
            }
        }
        if (d && d[2].split(/\s+/).length <= 8 && !UNSAFE.test(d[2])) {
            const kv = { label: d[2].trim(), sep: d[3].trim().length >= 4 ? '...' : d[3].trim().replace(/:$/, ''), dots: true, empty: !d[4] };
            // (A label with a digit, its leader after a space: undoDigitLabels.)
            if (digit && /^ /.test(d[3])) kv.digitLabel = true;
            return kv;
        }
        const m = body.match(KV);
        if (!m) return null;
        const label = m[2].trim();
        if (label.split(/\s+/).length > 6 || NAMED_LIST.test(label)) return null;
        return { label, sep: m[3] };
    }

    // A label of a "label: value" pair (#517): up to four words, the first
    // starting with a letter, an optional space and the colon, then a
    // space, the end of the line, or a value glued to the colon (no ":",
    // "/" or space: "image:flash:/x" and "http://" are no labels). Labels
    // with a digit are matched too, to be refused (pairsOf).
    const PAIR_LABEL = /([A-Za-z][A-Za-z0-9()/_.'+-]*(?: [A-Za-z0-9()/_.'+-]+){0,3}?)( ?):(?=[ \t]|$|[^\s:/])/g;

    /** pairStart: a pair's label may start at s of raw: the line's first word, or after "," / ";" or two or more spaces. */
    function pairStart(raw, s, indent) {
        if (s === indent) return true;
        let k = s - 1;
        let spaces = 0;
        while (k >= indent && (raw[k] === ' ' || raw[k] === '\t')) {
            k--;
            spaces++;
        }
        return spaces > 0 && k >= indent && (raw[k] === ',' || raw[k] === ';' || spaces >= 2);
    }

    /**
     * pairsOf reads a line of "label: value" pairs (#517): a label at the
     * line's start and one after each "," or ";" or run of two or more
     * spaces. Each pair is {label, spaceColon (a space before the colon),
     * glued (the value glued to the colon), value, quoted (a "…" value,
     * given without its quotes), sep ("," / ";" after the value, or ''
     * for spaces), spaceSep (spaces before that sep)}; the last pair has
     * no sep. Returns null when the line isn't such a line: no label at
     * its start, a label with a digit or no word of two letters, or text
     * a template can't hold.
     */
    function pairsOf(raw) {
        const indent = raw.length - raw.replace(/^[ \t]+/, '').length;
        const found = [];
        // Quoted text holds no label ("Slot 1, DESCR: fake").
        const quotes = [];
        for (let q = raw.indexOf('"'); q >= 0; q = raw.indexOf('"', q + 1)) quotes.push(q);
        const inQuotes = at => quotes.filter(q => q < at).length % 2 === 1;
        PAIR_LABEL.lastIndex = indent;
        let m;
        while ((m = PAIR_LABEL.exec(raw))) {
            if (!pairStart(raw, m.index, indent) || inQuotes(m.index)) continue;
            // A value glued to its colon only in a column layout (after two
            // or more spaces): "Disabled, scale:8M level:10" is one value.
            // Nor a MAC or time ("aa:bb:cc:dd:ff:00"): the label is no hex
            // word and the glued word holds no other colon.
            const glued = !/^ ?:[ \t]|^ ?:$/.test(raw.slice(m.index + m[1].length, m.index + m[0].length + 1));
            if (glued && (!/ {2}$/.test(raw.slice(0, m.index)) || /^[0-9a-f]+$/i.test(m[1]) || /^[^\s]*:/.test(raw.slice(m.index + m[0].length)))) continue;
            const words = m[1].split(' ');
            if (/\d/.test(m[1]) || !words.some(isAnchor) || NAMED_LIST.test(m[1])) return null;
            found.push({ start: m.index, label: m[1], spaceColon: m[2] !== '', end: m.index + m[0].length });
        }
        if (found.length === 0 || found[0].start !== indent || UNSAFE.test(raw) || /\t/.test(raw)) return null;
        const pairs = found.map((f, k) => {
            const last = k === found.length - 1;
            const region = raw.slice(f.end, last ? raw.length : found[k + 1].start);
            const p = { label: f.label, spaceColon: f.spaceColon, sep: null, spaceSep: false };
            let lead, value;
            if (last) {
                lead = region.match(/^ */)[0];
                value = region.trim();
            } else {
                const c = region.match(/^( *)(.*?)( *)([,;]) *$/);
                if (c) {
                    [, lead, value] = c;
                    p.sep = c[4];
                    // An empty value takes the separator glued: the space
                    // before the capture reads any spaces before it.
                    p.spaceSep = value !== '' && c[3] !== '';
                } else {
                    const s = region.match(/^( *)(.*?) {2,}$/);
                    [, lead, value] = s;
                    p.sep = '';
                }
            }
            p.glued = lead === '' && value !== '';
            p.quoted = value.length >= 2 && value[0] === '"' && value[value.length - 1] === '"' && !value.slice(1, -1).includes('"');
            p.value = p.quoted ? value.slice(1, -1) : value;
            return p;
        });
        // A value before a separator that holds one itself ("external, path
        // is valid, not best reason: …") can't be told from the pairs.
        if (pairs.some(p => p.sep && !p.quoted && /[,;]/.test(p.value))) return null;
        // Nor can a value set apart by spaces that holds two spaces itself
        // ("Port: Gi1  Mac:de:ad:…  Vlan:10": "Mac:" is no label, so the
        // value would run into it).
        if (pairs.some(p => p.sep === '' && !p.quoted && / {2}/.test(p.value))) return null;
        return pairs;
    }

    /** pairForm is what a pair's template text depends on: its label, colon, quotes and separator. */
    const pairForm = p => `${p.label}|${p.spaceColon ? 1 : 0}${p.glued ? 1 : 0}${p.quoted ? 1 : 0}|${p.sep === null ? '$' : p.sep + (p.spaceSep ? ' ' : '')}`;

    // label   :value (#509): a label of single-spaced words with no ":",
    // padded with spaces up to a colon, the value glued to the colon or
    // after a space (or nothing: an empty value).
    const PKV = /^([ \t]*)([^:\s]+(?: [^:\s]+)*)([ \t]+):(.*)$/;

    // The same with the label glued to its colon ("Propagate MacFlush:
    // Disabled"), a value after a space or none: one of a padded block when
    // its colon is in the block's colon column (#601).
    const GKV = /^([ \t]*)([^:\s]+(?: [^:\s]+)*)():( .*)?$/;

    /**
     * pkvOf reads a padded label/value line: {label, pad, col, glued,
     * value, raw, more}, or null. With labelGlued, a label glued to its
     * colon is read too (pad 0, labelGlued set). more is the pairs after
     * the first one (morePairs, #601).
     */
    function pkvOf(raw, labelGlued = false) {
        const text = raw.replace(/\s+$/, '');
        const m = text.match(PKV) || (labelGlued ? text.match(GKV) : null);
        if (!m) return null;
        const label = m[2];
        // A label word must anchor the line under gate 1's catch-all rule
        // (or be captured: a word with a digit).
        if (!/^[A-Za-z0-9(]/.test(label) || label.split(' ').length > 8 || UNSAFE.test(label) || NAMED_LIST.test(label) || !label.split(' ').some(w => isAnchor(w) || /\d/.test(w))) return null;
        const rest = m[4] || '';
        const q = {
            label, pad: m[3].replace(/\t/g, '  ').length, col: m[1].length + m[2].length + m[3].length,
            glued: !/^\s/.test(rest), value: rest.trim(), raw: rest,
        };
        if (m[3] === '') {
            // A glued label is no label of a glued value ("http://x"). A
            // digit in it ("Assigned IPv6:") only when asked: joinGluedLabels
            // takes such a label in a padded block's colon column.
            if (!/[A-Za-z]{2}/.test(label) || (/\d/.test(label) && labelGlued !== 'digit')) return null;
            q.labelGlued = true;
        }
        const more = morePairs(rest);
        if (more) {
            q.raw = rest.slice(0, more.at);
            q.value = q.raw.trim();
            q.more = more.pairs;
            // A later pair's lead label: a label after different leads is a
            // field per lead (review 1 of #602).
            q.more.forEach(p => (p.lead = label));
            if (more.items) {
                q.items = true;
                q.glued = false;
                q.more.forEach(p => (p.of = label));
            }
        }
        return q;
    }

    // A pair after the first on a padded line (#601): two or more spaces,
    // a label of up to five words with no digit, an optional pad before the
    // colon, then a space or the line's end.
    const MORE_PAIR = /( {2,})([A-Za-z][A-Za-z()/_.'+-]*(?: [A-Za-z()/_.'+-]+){0,4}?)( *):(?= |$)/g;
    // A word ending in a colon before a space or the end: an item of a
    // "name: value" list ("Parent: (1)none  Tunnel: (1)AES").
    const ITEM_LABEL = /(?:^|\s)[A-Za-z][^\s:]*:(?:\s|$)/;
    // A word with a space before its colon: "Uplink :" (review 2 of #602).
    const SPACED_LABEL = /(?:^|\s)[A-Za-z][^\s:]* :(?:\s|$)/;
    // An item's value numbered "(1)" ("(1)AES256"): one of a list of items
    // that is one value (review 1 of #602).
    const ITEM_VALUE = /^\(\d+\)\S*$/;
    // A whole value that is such a list ("Parent: (1)none  Tunnel:
    // (1)AES"): the items two spaces or more apart. It holds no next pair.
    const ITEM_LIST = /^[A-Za-z][^\s:]*: \(\d+\)\S*(?: {2,}[A-Za-z][^\s:]*: \(\d+\)\S*)*$/;
    // A value ending in a label: "x Uplink :", "IPv6:" (review 2 of #602).
    const LABEL_END = /(?:^|\s)[A-Za-z][^\s:]* ?:$/;

    /**
     * morePairs reads the pairs after a padded line's first value
     * ("alice      Index        : 12", #601): {at (where the first
     * value's text ends), pairs: [{label, padded, value, raw}]}, or null
     * when there are none. Each value runs up to the gap before the next
     * label. A value that is a list of "name: value" items is one value: a
     * line with one splits nowhere.
     */
    function morePairs(rest) {
        if (!/ {2}/.test(rest)) return null;
        const found = [];
        MORE_PAIR.lastIndex = 0;
        let m;
        while ((m = MORE_PAIR.exec(rest))) {
            const words = m[2].split(' ');
            if (!words.some(isAnchor) || UNSAFE.test(m[2])) continue;
            found.push({ start: m.index, label: m[2], padded: m[3] !== '', end: m.index + m[0].length });
        }
        if (found.length === 0) return null;
        const pairs = found.map((f, k) => {
            const raw = rest.slice(f.end, k + 1 < found.length ? found[k + 1].start : rest.length);
            return { label: f.label, padded: f.padded, value: raw.trim(), raw };
        });
        let first = rest.slice(0, found[0].start);
        // A value before a later label with a gap in it ("4,524,902
        // Buffers    Free    :") holds a word of the next column: the line
        // is no line of pairs (review 1 of #602).
        if ([first].concat(pairs.slice(0, -1).map(p => p.raw)).some(v => / {2}/.test(v.trim()))) return null;
        // A value that starts with an item's label is a list of items
        // ("Packets: 5  Bytes: 10"): each item a pair, named under the
        // line's label (of), the line's label holding no value. So is a
        // label with no value of its own before two or more pairs, however
        // many spaces follow its colon ("Timeout :    Configured:  10
        // minutes    Current:  30 minutes", review 1 of #602).
        const lead = first.match(/^ *([A-Za-z][A-Za-z()/_.'+-]*):(?= |$)/);
        let items = false;
        if (lead && isAnchor(lead[1]) && !UNSAFE.test(lead[1])) {
            const raw = first.slice(lead[0].length);
            pairs.unshift({ label: lead[1], padded: false, value: raw.trim(), raw });
            first = '';
            items = true;
        } else if (first.trim() === '' && pairs.length >= 2) {
            items = true;
        }
        // Items numbered "(1)" ("Parent: (1)none  Tunnel: (1)AES") are
        // one value, kept whole: their names are values that vary per
        // record, never field names (review 1 of #602).
        if (items && pairs.every(p => ITEM_VALUE.test(p.value))) return null;
        // No value of a line of pairs holds a label, glued to its colon or
        // not ("x Uplink :" before "Radio :", review 2 of #602): the line
        // is then no line of pairs.
        if ([first].concat(pairs.map(p => p.value)).some(v => ITEM_LABEL.test(v.trim()) || SPACED_LABEL.test(v.trim()))) return null;
        return { at: items ? 0 : found[0].start, pairs, items };
    }

    /**
     * markPadded marks a sample's padded label/value lines (L.pkv, #509):
     * every line with a space before its colon in a run of such lines (no
     * blank line between) where one is padded with two or more spaces
     * ("Core Freq : 1200MHz" next to "Device   : x"). Such a line is a
     * label/value line (kind data, L.kv set, so no table takes it as a row).
     */
    function markPadded(lines) {
        let i = 0;
        while (i < lines.length) {
            const p = lines[i].kind === 'blank' || lines[i].kind === 'pipe' || lines[i].legend ? null : pkvOf(lines[i].raw);
            if (!p) {
                i++;
                continue;
            }
            const run = [[lines[i], p]];
            let j = i + 1;
            for (; j < lines.length; j++) {
                const q = lines[j].kind === 'blank' || lines[j].kind === 'pipe' || lines[j].legend ? null : pkvOf(lines[j].raw);
                if (!q) break;
                run.push([lines[j], q]);
            }
            const padded = run.some(([, q]) => q.pad >= 2);
            if (padded) run.forEach(([L, q]) => setPadded(L, q));
            i = j;
        }
    }

    /**
     * joinGluedLabels makes a line whose label is glued to its colon one of
     * the padded block it sits in (#601): it has a second pair and its
     * colon is in the column of a padded line next to it ("Propagate
     * MacFlush: Disabled      Per Svc Hashing   : Enabled" under "Snd
     * Flush on Fail :"), or its label is a pair after the first on padded
     * lines (a wrapped "Is Router: TRUE").
     */
    function joinGluedLabels(all) {
        const later = new Set(all.flat().filter(L => L.pkv && L.pkv.more).flatMap(L => L.pkv.more.map(p => `${L.indent}|${p.label}`)));
        all.forEach(lines => {
            for (let changed = true; changed;) {
                changed = false;
                lines.forEach((L, i) => {
                    // A line of pairs (pairsOf) is read as such.
                    if (L.pkv || L.pairs || L.legend || L.kind === 'blank') return;
                    const near = [lines[i - 1], lines[i + 1]].filter(N => N && N.pkv && N.indent === L.indent);
                    // A lone glued label (no second pair) in the colon
                    // column of padded lines on both sides is one of the
                    // block, a digit in its label or not ("Assigned IPv6:",
                    // review 1 of #602); elsewhere it reads as before.
                    // (Not one ending in "," or ";": a line of a list
                    // set apart by commas reads as before.)
                    const between = x => !x.more && !/[,;]$/.test(x.value) && near.length === 2 && near.every(N => N.pkv.col === x.col);
                    let q = pkvOf(L.raw, true);
                    if (!q) {
                        const d = pkvOf(L.raw, 'digit');
                        if (d && d.labelGlued && between(d)) q = d;
                    }
                    // So is a line of pairs set apart by "," or ";" ("0,
                    // M-cast Frames  : 7,"), or one with a second label after
                    // one space ("0x0 Bit Error Rate(since linkup): 0x0").
                    if (!q || !q.labelGlued || /(?:[,;]| [^\s:]*[A-Za-z]{2}[^\s:]*) *[A-Za-z][^:,;]*:(?= |$)/.test(q.more ? '' : q.value)) return;
                    if ((q.more && !q.items && near.some(N => N.pkv.col === q.col)) || between(q) || (near.length && later.has(`${L.indent}|${q.label}`))) {
                        setPadded(L, q);
                        changed = true;
                    }
                });
            }
        });
    }

    function setPadded(L, q) {
        // (A "|" table's stand-in line, pipeTables, is no label line.)
        if (L.kind === 'pipe') return;
        L.pkv = q;
        delete L.pairs;
        L.kind = 'data';
        L.kv = { label: q.label, sep: ':', padded: true };
    }

    /** isAnchor: a literal word that anchors a catch-all capture under gate 1 (two letters in a row, no digit: "F/S/P" is none). */
    function isAnchor(word) {
        return /[A-Za-z]{2}/.test(word) && !/\d/.test(word);
    }

    function tokensOf(raw) {
        const out = [];
        const re = /\S+/g;
        let m;
        while ((m = re.exec(raw))) {
            out.push({ text: m[0], start: m.index, end: m.index + m[0].length });
        }
        return out;
    }

    // ------------------------------------------------- values of words (#514)

    // A date-time or duration is one value, whatever its spaces (#514):
    // "2021-08-31 08:48:11 MSK", "Tue May 10 09:18:37.433 UTC",
    // "Thu 27-Jan-11 12:07", "154 days, 19:16", "0 d, 0 h, 11 m, 54 s".
    // Each word of the sample is one of these classes; spanAt reads a run
    // of them that makes a date-time or a duration.
    const MONTHS = new Set(['jan', 'feb', 'mar', 'apr', 'may', 'jun', 'jul', 'aug', 'sep', 'sept', 'oct', 'nov', 'dec', 'january', 'february', 'march', 'april', 'june', 'july', 'august', 'september', 'october', 'november', 'december']);
    const WEEKDAYS = new Set(['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun', 'monday', 'tuesday', 'wednesday', 'thursday', 'friday', 'saturday', 'sunday']);
    // A duration's unit word.
    const TIME_UNIT = /^(?:y|yrs?|years?|w|wks?|weeks?|d|days?|h|hrs?|hours?|m|mins?|minutes?|s|secs?|seconds?)$/i;
    // A clock time, maybe after a "*" or "." (an NTP sync mark).
    const CLOCK = /^[*.]?\d{1,2}:\d{2}(?::\d{2})?(?:\.\d+)?(?:[AP]M)?$/;
    // A date of numbers and maybe a month name ("2021-08-31", "08/31/2021",
    // "27-Jan-11", "aug/16/1970").
    const DATE = /^(?:\d{4}[-/.]\d{1,2}[-/.]\d{1,2}|\d{1,2}[-/.]\d{1,2}[-/.]\d{2,4}|\d{1,2}[-/][A-Za-z]{3,9}[-/]\d{2,4}|[A-Za-z]{3,9}[-/]\d{1,2}[-/]\d{2,4})$/;
    // A compact duration ("22w0d", "1d02h", "6w6d").
    const COMPACT = /^\d+[ywdhms](?:\d+[ywdhms])+$/;
    // A timezone: a listed abbreviation, or an offset ("+05:30", "UTC+8",
    // "GMT-05:00"). Any other capitalised word after a date-time ("CORE",
    // "ACK", "ONT", "DOWN", "RST", "MCAST") is not part of it.
    const ZONES = new Set(['UTC', 'UT', 'GMT', 'Z', 'ZULU', 'UCT', 'EST', 'EDT', 'CST', 'CDT', 'MST', 'MDT', 'PST', 'PDT', 'AKST', 'AKDT', 'HST', 'AST', 'ADT', 'NST', 'NDT',
        'MSK', 'MSD', 'WET', 'WEST', 'BST', 'IST', 'CET', 'CEST', 'MET', 'MEST', 'EET', 'EEST', 'SAST', 'CAT', 'EAT', 'WAT', 'JST', 'KST', 'HKT', 'SGT', 'PHT', 'WIB', 'ICT', 'PKT', 'GST',
        'AEST', 'AEDT', 'ACST', 'ACDT', 'AWST', 'NZST', 'NZDT', 'ART', 'BRT', 'BRA', 'BRST', 'AMT', 'CLT', 'COT', 'PET', 'VET', 'UYT', 'PYT', 'BOT', 'ECT', 'IDT', 'TRT']);
    const OFFSET = /^(?:UTC|GMT)?[+-]\d{1,2}(?::?\d{2})?$/;
    const isZone = w => ZONES.has(w) || (OFFSET.test(w) && (/^[A-Z]/.test(w) || /^[+-]\d{2}:?\d{2}$/.test(w)));

    /** wordClass is a sample word's class for spanAt: 'wd', 'mon', 'num', 'year', 'clock', 'date', 'compact', 'zone', 'unit' or ''. */
    function wordClass(w) {
        if (!/\d/.test(w)) {
            if (!/^[A-Za-z]+[.,]?$/.test(w)) return '';
            const low = w.replace(/[.,]$/, '').toLowerCase();
            if (WEEKDAYS.has(low)) return 'wd';
            if (MONTHS.has(low)) return 'mon';
            if (isZone(w)) return 'zone';
            if (TIME_UNIT.test(w.replace(/,$/, ''))) return 'unit';
            return '';
        }
        if (/^\d+,?$/.test(w)) return w.length - (w.endsWith(',') ? 1 : 0) === 4 ? 'year' : w.length - (w.endsWith(',') ? 1 : 0) <= 2 ? 'num' : 'int';
        if (CLOCK.test(w.replace(/,$/, ''))) return 'clock';
        if (DATE.test(w)) return 'date';
        if (COMPACT.test(w)) return 'compact';
        if (isZone(w)) return 'zone';
        return '';
    }

    // A line that may hold a span: a clock, a date, a compact duration, a
    // number before a time unit, or a weekday or month name (a quick test
    // before the words are read).
    const MAY_SPAN = /\d:\d\d|\d[-/.][\dA-Za-z]+[-/.]\d|[A-Za-z]{3}[-/]\d|\d[ywdhms]\d|\d,? +(?:y|yrs?|years?|w|wks?|weeks?|d|days?|h|hrs?|hours?|m|mins?|minutes?|s|secs?|seconds?)\b|\b(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*\.?,? +\d/i;

    // The longest span of words spanAt reads.
    const MAX_SPAN = 12;

    /**
     * spanAt reads a date-time or duration from word i of count words
     * (word(k) is {core, cls}: the word without a bracket before it or a
     * bracket after it, and its class; gap(k) is the spaces before word
     * k): {end (exclusive), kind ('time', 'duration' or 'compact')}, or
     * null. It needs two or more words; one word is one value already.
     */
    function spanAt(word, count, i, gap) {
        // A span's words are one space apart (a table's columns are two or
        // more: "4w2d      00:01:41" is two values), but for a day padded
        // to two places after its month ("Mon Jan  2 16:12:20").
        const close = k => gap(k) === 1 || (gap(k) === 2 && word(k).cls === 'num' && word(k).core.length === 1 && word(k - 1).cls === 'mon');
        const cls = k => (k < count && k < i + MAX_SPAN && (k === i || (close(k) && cls(k - 1) !== null)) ? word(k).cls : null);
        // Words glued to a comma end a date-time but not a duration's parts.
        const comma = k => /,$/.test(word(k).core);
        let k = i;
        // A clock first: "18:57:38.347 UTC Mon Oct 19 2015".
        if (cls(k) === 'clock' && !comma(k)) {
            let j = k + 1;
            if (cls(j) === 'zone') j++;
            if (cls(j) === 'wd') j++;
            // "… Apr 5 2025 UTC": a zone may follow the year.
            if (cls(j) === 'mon' && cls(j + 1) === 'num' && cls(j + 2) === 'year') return { end: j + 3 + (!comma(j + 2) && cls(j + 3) === 'zone' ? 1 : 0), kind: 'time' };
            return null;
        }
        // [weekday] month day [year] [clock] [zone] [year], with a year or
        // a clock: "Tue May 10 09:18:37.433 UTC", "JAN  1 2000".
        // [weekday] date [clock] [zone]: "Thu 27-Jan-11 12:07",
        // "2021-08-31 08:48:11 MSK".
        if (cls(k) === 'wd' && !comma(k) && (cls(k + 1) === 'mon' || cls(k + 1) === 'date')) k++;
        if (cls(k) === 'mon' && cls(k + 1) === 'num') {
            let j = k + 2;
            let full = false;
            // "Dec 4, 2026 07:08:17": the day may carry a comma when a year
            // and a clock follow.
            if (cls(j) === 'year' && (!comma(k + 1) || (!comma(j) && cls(j + 1) === 'clock'))) {
                full = true;
                j++;
            }
            if (!comma(j - 1) && cls(j) === 'clock') {
                full = true;
                j++;
                const zoned = !comma(j - 1) && cls(j) === 'zone';
                if (zoned) j++;
                if (!comma(j - 1) && cls(j) === 'year') {
                    j++;
                    // "Thu Dec 4 07:09:20 2026 CDT": a zone after the year.
                    if (!zoned && !comma(j - 1) && cls(j) === 'zone') j++;
                }
            }
            return full ? { end: j, kind: 'time' } : null;
        }
        if (cls(k) === 'date' && !comma(k) && cls(k + 1) === 'clock') {
            let j = k + 2;
            if (!comma(j - 1) && cls(j) === 'zone') j++;
            return { end: j, kind: 'time' };
        }
        if (k !== i) return null;
        // A compact duration and a clock: "22w0d 19:16".
        if (cls(k) === 'compact' && !comma(k) && cls(k + 1) === 'clock') return { end: k + 2, kind: 'compact' };
        // Numbers with time units, then maybe a clock: "154 days, 19:16",
        // "0 d, 0 h, 11 m, 54 s", "1 week, 3 days, 16 hours".
        let j = k;
        let n = 0;
        while ((cls(j) === 'num' || cls(j) === 'int') && !comma(j) && cls(j + 1) === 'unit') {
            n++;
            j += 2;
            if (!comma(j - 1)) break;
        }
        if (n >= 1 && comma(j - 1) && cls(j) === 'clock') {
            n++;
            j++;
        }
        // The last part's comma is no part of the duration.
        return n >= 2 ? { end: j, kind: 'duration' } : null;
    }

    /** shapeOf is a word's shape as a regex: each run of digits "\d+", of letters "[A-Za-z]+", other characters escaped. */
    const shapeOf = w => w.replace(/\d+|[A-Za-z]+|[^\dA-Za-z]/g, s => (/\d/.test(s) ? '\\d+' : /[A-Za-z]/.test(s) ? '[A-Za-z]+' : (s === '|' ? '\\x7c' : s === '"' ? '\\x22' : s.replace(/[.*+?^${}()[\]\\]/g, '\\$&'))));

    /** classRe is the regex of a span's word (a word of valueTokens), its "," optional. */
    function classRe(w) {
        const core = w.core.replace(/,$/, '');
        let re;
        switch (w.cls) {
        case 'wd': re = '[A-Za-z]{3,9}'; break;
        case 'mon': re = '[A-Za-z]{3,9}\\.?'; break;
        case 'num': case 'year': case 'int': re = '\\d+'; break;
        case 'clock': re = '[*.]?\\d{1,2}:\\d{2}(?::\\d{2})?(?:\\.\\d+)?(?:[AP]M)?'; break;
        // (No "|" in a pattern: it would split the capture's functions.)
        case 'zone': re = /\d/.test(core) ? '(?:[A-Z]{3})?[+-]\\d{1,2}(?::?\\d{2})?' : '[A-Z]{1,5}'; break;
        case 'unit': re = '[A-Za-z]+'; break;
        case 'compact': re = '\\d+[a-z](?:\\d+[a-z])+'; break;
        default: re = shapeOf(core);
        }
        return re + ',?';
    }

    /**
     * spanRe is a span's pattern: its words' (classRe), one space or more
     * between them. A month and day then a year and a clock, in either
     * order ("Dec 03 16:37:44 2019", "Jan 20 2024 14:53:47"), take one
     * pattern for both orders (#557): a device prints one or the other,
     * and a template made from one sample must read the other.
     */
    function spanRe(ws) {
        const res = ws.map(classRe);
        const cls = ws.map(w => w.cls);
        const m = cls.findIndex((c, k) => c === 'mon' && cls[k + 1] === 'num');
        if (m >= 0) {
            const a = m + 2;
            const pair = (cls[a] === 'year' && cls[a + 1] === 'clock') || (cls[a] === 'clock' && cls[a + 1] === 'year');
            if (pair) {
                const clock = res[cls[a] === 'clock' ? a : a + 1];
                res.splice(a, 2, `(?:\\d{4},? +)?${clock}(?: +\\d{4},?)?`);
            }
        }
        return res.join(' +');
    }

    // A duration of numbers with time units, maybe a clock last: one
    // pattern for every length ("3 days, 4 hours" and "1 year, 2 weeks, …").
    const DURATION_RE = '\\d+ +[A-Za-z]+(?:,? +\\d+ +[A-Za-z]+){0,6}(?:,? +\\d{1,2}:\\d{2}(?::\\d{2})?)?';

    /**
     * valueTokens is a line's words (tokensOf) with each date-time or
     * duration of two or more words joined into one (#514): {text, start,
     * end, span: {kind, pre, suf, re}}, text the raw text from its first
     * word to its last, pre a bracket glued before it, suf a "," or bracket
     * glued after it, re its words' pattern (classRe, one space or more
     * between them).
     */
    function valueTokens(raw, tokens) {
        if (tokens.length < 2 || !MAY_SPAN.test(raw)) return tokens;
        // Each word's brackets, separator and class, worked out when
        // spanAt first asks.
        const words = new Array(tokens.length);
        const word = k => {
            if (!words[k]) {
                const t = tokens[k].text;
                const m = t.match(/^([([]?)(.*?)([)\]]?[,;]?)$/);
                const w = m[2] ? { core: m[2], pre: m[1], suf: m[3] } : { core: t, pre: '', suf: '' };
                // A comma inside a span is a word's own ("days,"): classes
                // read the core with it, so spanAt sees it.
                if (w.suf.endsWith(',') && !/^[)\]]/.test(w.suf)) {
                    w.core += ',';
                    w.suf = w.suf.slice(0, -1);
                }
                w.cls = wordClass(w.core);
                words[k] = w;
            }
            return words[k];
        };
        // A span starts at a word with a digit or a weekday or month name.
        const mayStart = t => /\d/.test(t) || /^[A-Za-z]{3,9}[.,]?$/.test(t);
        const out = [];
        for (let i = 0; i < tokens.length;) {
            // A bracket opens a span only on its first word, and closes it
            // only on its last.
            const sp = mayStart(tokens[i].text) && (word(i).suf === '' || word(i).suf === ',') ? spanAt(word, tokens.length, i, k => tokens[k].start - tokens[k - 1].end) : null;
            let ok = !!sp;
            for (let k = i; ok && k < sp.end; k++) ok = (k === i || word(k).pre === '') && (k === sp.end - 1 || word(k).suf === '');
            if (!ok) {
                out.push(tokens[i]);
                i++;
                continue;
            }
            const first = tokens[i];
            const last = tokens[sp.end - 1];
            const text = raw.slice(first.start, last.end);
            let suf = word(sp.end - 1).suf;
            // The last word's comma ends the value.
            if (/,$/.test(word(sp.end - 1).core)) suf = ',' + suf;
            const re = spanRe(words.slice(i, sp.end));
            out.push({ text, start: first.start, end: last.end, span: { kind: sp.kind, pre: word(i).pre, suf, re } });
            i = sp.end;
        }
        return out;
    }

    /**
     * markSequence sets seqNo on the lines of a sequence-numbered list
     * ("10 match community blue", "20 set local-preference 200"): two or
     * more lines in a row at one indent, each led by a number, the
     * numbers multiples of five that rise. The words after such a number
     * are the line's rule, not its name (#516).
     */
    function markSequence(lines) {
        const lead = L => (L.kind !== 'blank' && L.tokens.length >= 2 && /^\d+$/.test(L.tokens[0].text) ? Number(L.tokens[0].text) : -1);
        for (let i = 0; i < lines.length;) {
            let j = i + 1;
            const n = lead(lines[i]);
            if (n > 0 && n % 5 === 0) {
                while (j < lines.length && lines[j].indent === lines[i].indent && lead(lines[j]) > lead(lines[j - 1]) && lead(lines[j]) % 5 === 0) j++;
                if (j - i >= 2) for (let k = i; k < j; k++) lines[k].seqNo = true;
            }
            i = j;
        }
    }

    /** lineInfo describes one sample line. */
    function lineInfo(raw, sample, index) {
        const indent = raw.match(/^\s*/)[0];
        const body = raw.slice(indent.length).replace(/\s+$/, '');
        const info = { raw: raw.replace(/\s+$/, ''), sample, index, indent, body, tokens: tokensOf(raw) };
        info.vtokens = valueTokens(info.raw, info.tokens);
        if (!body) info.kind = 'blank';
        else if (isSeparatorLine(body)) info.kind = 'sep';
        else {
            info.kv = kvOf(raw);
            // A dot-leader label with no value is literal text: no value,
            // header or row (#518).
            if (info.kv && info.kv.empty) {
                info.kv = null;
                info.emptyLabel = true;
                info.notHeader = true;
            }
            // Several "label: value" pairs, or a quoted value (#517).
            if (info.kv && !info.kv.dots) {
                const ps = pairsOf(info.raw);
                if (ps && (ps.length > 1 || ps[0].quoted)) info.pairs = ps;
            }
            info.hasDigit = /\d/.test(body);
            info.kind = info.hasDigit || info.kv ? 'data' : 'text';
            if (!info.kv) info.eq = eqOf(info.tokens);
            if (info.eq) info.kind = 'data';
        }
        return info;
    }

    // A key=value word (#519): a key of letters, digits, "-", "_", "." or
    // "/", starting with a letter, glued to "=".
    const EQ_KEY = /^([A-Za-z][\w./-]*)=/;
    // A leading word eqGroup reads as the row's index ("0", "2:", "7.").
    // For #984 it is a cue of value kind, used fallback-only: where the
    // words before the first key= are an index on some rows and not on
    // others, the build is that of generate-core/60 (joinOnePairs,
    // eqGroup); it never makes a reading other than 60's.
    const EQ_INDEX = /^\d+[:.]?$/;

    /**
     * eqOf reads a row of key=value words (#519): up to three words before
     * the first key= (an index, flags), then two or more key=value pairs,
     * each value the words up to the next key= (it may hold spaces, or be
     * empty). Returns {prefix: [token], pairs: [{key, toks}]}, or null.
     * (least: the pairs it needs; one for joinOnePairs, #984.)
     */
    function eqOf(tokens, least = 2) {
        const first = tokens.findIndex(t => EQ_KEY.test(t.text));
        if (first < 0 || first > 3 || tokens.some(t => UNSAFE.test(t.text))) return null;
        const pairs = [];
        tokens.slice(first).forEach(t => {
            const m = t.text.match(EQ_KEY);
            if (m) pairs.push({ key: m[1], tok: t, toks: [] });
            else pairs[pairs.length - 1].toks.push(t);
        });
        if (pairs.length < least) return null;
        return { prefix: tokens.slice(0, first), pairs };
    }

    /**
     * joinOnePairs reads a row of one key=value pair as a key=value row
     * (#984), its key= token layout as on a row of several: in each run of
     * lines with no blank or other line between them, rows of key=value
     * words (eqOf) or of one pair, a row of one pair at the indent of a row
     * of several joins their table ("1 vlan-id=373" among "0
     * name=ether1 vlan-id=10 mtu=1500"); in a run with no row of several,
     * two or more rows of one pair, all at one indent, are a table of
     * their own. A row of one pair after a blank line, or at another
     * indent, is read as before; so is a run under a header line with a
     * word over each word of every row. A row of one pair joins a run with
     * rows of several only where its key is a key of one of them: the
     * key= tokens of a value word ('comment="see x=1"', a pair x by
     * EQ_KEY) make no table for the rows of other keys around it; nor
     * does a run where a key of a row of several is on no other row
     * ('descr="see x=1"' among rows of descr). It returns the joins,
     * [{L, e}]: the build applies them (kvOff).
     */
    function joinOnePairs(lines) {
        const out = [];
        const one = L => L.kind !== 'blank' && !L.eq && !L.kv && !L.legend && L.tokens && L.tokens.length > 0 ? eqOf(L.tokens, 1) : null;
        let i = 0;
        while (i < lines.length) {
            const runs = [];
            let j = i;
            while (j < lines.length) {
                const e = lines[j].eq ? null : one(lines[j]);
                if (!lines[j].eq && !e) break;
                runs.push({ L: lines[j], e });
                j++;
            }
            // A line over the run with a word where each word of every row
            // starts, one word over each ("Name0" over "vlan-id=10"), is by
            // positions a header over its columns (as in eqHeaderless): the
            // run is read as before.
            const H = i > 0 ? lines[i - 1] : null;
            const over = H && H.kind !== 'blank' && H.tokens && H.tokens.length > 0 &&
                runs.every(({ L }) => L.tokens.length === H.tokens.length && L.tokens.every((t, k) => t.start === H.tokens[k].start));
            if (runs.length && !over) {
                const full = new Set(runs.filter(x => !x.e).map(x => x.L.indent));
                const ones = runs.filter(x => x.e);
                const indents = new Set(ones.map(x => x.L.indent));
                const keys = new Set(runs.filter(x => !x.e).flatMap(x => x.L.eq.pairs.map(p => p.key)));
                const rows = key => runs.filter(x => (x.e || x.L.eq).pairs.some(p => p.key === key)).length;
                const twice = [...keys].every(key => rows(key) >= 2);
                let join = full.size ? twice ? ones.filter(x => full.has(x.L.indent) && keys.has(x.e.pairs[0].key)) : [] :
                    ones.length >= 2 && indents.size === 1 ? ones : [];
                // In its run, a join leaves the index/flags reading as it
                // was (eqGroup checks the whole group, kvClash): its words before the first key= are as
                // many as on a row of several, and the index reading of
                // the rows of several stays ("R vlan-id=373" would turn
                // "0 X" into flags); rows of one pair each, a table of
                // their own, have as many words there and all or none an
                // index ("* vlan-id=up" over "3 vlan-id=static" would read
                // "3" as flags). Else none joins (kvOff).
                const fulls = runs.filter(x => !x.e).map(x => x.L.eq);
                const lens = new Set(fulls.map(e => e.prefix.length));
                const idx = es => es.every(e => e.prefix.length === 0 || EQ_INDEX.test(e.prefix[0].text));
                if (fulls.length && (join.some(x => !lens.has(x.e.prefix.length)) || idx(fulls) !== idx(fulls.concat(join.map(x => x.e))))) join = [];
                if (!fulls.length && (new Set(join.map(x => x.e.prefix.length)).size > 1 ||
                    new Set(join.filter(x => x.e.prefix.length).map(x => idx([x.e]))).size > 1)) join = [];
                out.push(...join);
            }
            i = Math.max(j, i + 1);
        }
        return out;
    }

    /**
     * eqHeaderless: rows a header line would take are key=value rows that
     * take none (#984): their keys name them ("/ip address" over "add
     * address=192.0.2.1/30 disabled=no …" is no header of two columns).
     * Only where each row has at most one word before its first key=,
     * whatever its kind: rows with two words or more there ("1  eth0
     * mtu=1500" as "A  eth0  mtu=1500") keep the header over those
     * columns. Nor where each word of the header H starts where
     * a word of every row does, one word over each ("Name  Value" over
     * "mtu   x=1"): by positions, a header over its columns.
     */
    function eqHeaderless(rows, H) {
        if (kvOff || !rows.length || !rows.every(r => r.eq)) return false;
        const out = !(H && H.tokens && rows.every(r => r.tokens.length === H.tokens.length && r.tokens.every((t, k) => t.start === H.tokens[k].start))) &&
            rows.every(r => r.eq.prefix.length <= 1);
        // (One decision per header line, in every sample and run: rows
        // under the same header line that take it in one place and refuse
        // it in another would leave the rows that take it read without
        // the doubt that made generate-core/60 loud, #984 review r985c
        // M2. Then the build is made again as on 60, kvClash.)
        if (H && H.tokens && H.tokens.length) {
            const k = H.tokens.map(t => t.text).join(' ');
            if (!kvHeads.has(k)) kvHeads.set(k, out);
            else if (kvHeads.get(k) !== out) kvClash = true;
        }
        return out;
    }

    // ---------------------------------------------------------- structure

    /**
     * markedRow: data line L is a marked row over row n of its table, not
     * a section over it (#916 item 3): L's first word starts with a mark
     * (markFlags': "*", "#", ">", "+" or "!", glued to a letter or digit)
     * one column left of n's first word, n one space more indented, and
     * every later word of L starts where n's does ("*eth0  up  10" over
     * " eth1  up  20"). By positions: the mark sits in the space before
     * the column, as markFlags reads it.
     */
    function markedRow(L, n) {
        if (!n || L.kind !== 'data' || n.kind !== 'data' || L.tokens.length < 2 || L.tokens.length !== n.tokens.length) return false;
        if (n.indent.length !== L.indent.length + 1 || !/^[*#>+!][A-Za-z0-9]/.test(L.tokens[0].text)) return false;
        return L.tokens.every((t, k) => k === 0 || t.start === n.tokens[k].start);
    }

    /**
     * structure splits one sample's lines (at one level) into items:
     * {kind: 'void'|'sep', line}, {kind: 'section', start, body: items},
     * {kind: 'table', header, rows} and {kind: 'stmt', line}.
     */
    function structure(lines, depth) {
        const items = [];
        const runs = alignRuns(lines);
        let i = 0;
        while (i < lines.length) {
            const L = lines[i];
            // A "|" table (pipeTables): its first row stands for it.
            if (L.pipeItem) {
                items.push({ kind: 'pipe', inst: L.pipeItem });
                i++;
                continue;
            }
            // A "|" table's frame or header line (pipeTables).
            if (L.pipeVoid) {
                items.push(L.pipeVoid === 'sep' ? { kind: 'sep', line: L.of } : { kind: 'void', line: L.of, why: 'header' });
                i++;
                continue;
            }
            if (L.kind === 'blank') {
                i++;
                continue;
            }
            if (L.kind === 'sep' && !L.stack) {
                items.push({ kind: 'sep', line: L });
                i++;
                continue;
            }
            // A legend line (markLegends) is the void group's (#576).
            if (L.legend) {
                items.push({ kind: 'void', line: L, why: 'legend' });
                i++;
                continue;
            }
            // Padded label/value lines (#509): a block of them, up to a blank
            // or separator line or another kind of line.
            if (L.pkv) {
                let j = i + 1;
                while (j < lines.length && lines[j].pkv) j++;
                items.push({ kind: 'kvblock', lines: lines.slice(i, j) });
                i = j;
                continue;
            }
            // Rows of key=value words (#519): one table, whatever their keys
            // and indent (a right-aligned index moves it).
            if (L.eq && depth < 3) {
                let j = i + 1;
                while (j < lines.length && lines[j].eq) j++;
                items.push({ kind: 'table', header: null, rows: lines.slice(i, j), eq: true });
                i = j;
                continue;
            }
            // A "Label:" line whose value is a row of column names over the
            // rows below it (#515): a table header, the label over the
            // first column.
            if (depth < 3 && L.kv && L.kv.sep === ':' && !L.hasDigit && !L.pkv) {
                const rows = labelHeaderRows(lines, i);
                if (rows.length > 0 && !eqHeaderless(rows, L)) {
                    items.push({ kind: 'table', header: L, rows, rule: null });
                    i += 1 + rows.length;
                    continue;
                }
            }
            // A header stacked over two or more lines (promoteText found it):
            // every header line and separator is a void line, then the rows.
            const st = L.stack;
            if (st && depth < 3 && lines[i + st.span - 1] === st.lines[st.span - 1]) {
                const rows = stackRows(lines, i + st.span);
                if (rows.length > 0 && !eqHeaderless(rows, st.lines[st.span - 1])) {
                    st.lines.forEach(h => items.push({ kind: h.kind === 'sep' ? 'sep' : 'void', line: h, why: 'header' }));
                    items.push({ kind: 'table', header: st.headers.find(h => h.kind === 'text'), headers: st.headers, rows });
                    i += st.span + rows.length;
                    continue;
                }
            }
            // A section: a line followed by more deeply indented lines (not
            // by an indented stacked header: its lines are a table's).
            // Labels right-aligned on their colon (#515) are not nested:
            // the deeper indent only pads the shorter label.
            // In a section's body, a data line set one space left of the
            // body's first line, between two lines of one indent
            // ("    Dead timer …" / "   Index 1/1, …" / "    First …"), is one
            // more line of the block, not a section over the lines after it
            // (#530): a slip of one space. A slip occurs once in the block:
            // lines one space left that repeat, with lines between ("  Queue
            // 1 stats" … "  Queue 2 stats"), are sub-headers (#560). A line
            // further out, one ending in
            // ":" ("    RSVP Resv Info:", "  Traffic Statistics for …:"), or
            // one indented by tabs is a section header.
            const n = i + 1 < lines.length ? lines[i + 1] : null;
            const p = i > 0 && lines[i - 1].kind !== 'blank' && lines[i - 1].kind !== 'sep' ? lines[i - 1] : null;
            const outdented = depth > 0 && L.kind === 'data' && p && n && /^ +$/.test(lines[0].indent) && /^ *$/.test(L.indent) &&
                L.indent.length === lines[0].indent.length - 1 && p.indent.length > L.indent.length && n.indent === p.indent && !/:$/.test(L.tokens[L.tokens.length - 1].text) &&
                lines.filter(x => x.kind !== 'blank' && x.indent === L.indent).length === 1;
            if (depth < 3 && n && !outdented && !markedRow(L, n) && n.kind !== 'blank' && n.kind !== 'sep' && !n.stack && n.indent.length > L.indent.length && L.tokens.length >= 1 && !(colonAligned(L, n) && runs[i] >= 3) && !paddedLabels(lines, i) && !rightAligned(L, n) &&
                (L.kind === 'data' || (L.tokens.length >= 2 && !/\d/.test(n.tokens[0].text)))) {
                let j = i + 1;
                while (j < lines.length && lines[j].kind !== 'blank' && lines[j].indent.length > L.indent.length) j++;
                // One blank line run at most, where markGoesOn found it
                // in every section of this start (#687).
                const k = blankRunEnd(lines, j);
                if (k > j && L.goesOn && sectionGoesOn(lines, i, k)) {
                    j = k;
                    while (j < lines.length && lines[j].kind !== 'blank' && lines[j].indent.length > L.indent.length) j++;
                }
                items.push({ kind: 'section', start: L, body: structure(lines.slice(i + 1, j), depth + 1) });
                i = j;
                continue;
            }
            if (L.kind === 'text') {
                // A header: text with two or more words, then (past separators)
                // rows of data that aren't label: value lines.
                // (A one-word row among them, loneRow, stays inside the run
                // so the table is one, #593, and is a line of its own
                // (cellRow), its word a value, #917 item 1: as a void line
                // of its literal text the sample's row had no record.)
                // (So is a one-word row of a table that starts with one,
                // #875 review: read as base read it when the table went
                // unrecognised, by a value line outside the table. A line
                // of the table's first cell alone would read every
                // one-word line of the input as a row, a title or a footer
                // too.)
                const own = rs => {
                    rs.forEach(r => (rs.lone.has(r) || (rs.lead && rs.lead.has(r))) && items.push({ kind: 'stmt', line: Object.assign(r, { cellRow: true }) }));
                    return rs.filter(r => !rs.lone.has(r) && !(rs.lead && rs.lead.has(r)));
                };
                let j = i + 1;
                while (j < lines.length && lines[j].kind === 'sep') j++;
                // Its rows after other lines (promoteText's rowsFrom): those
                // lines are read on their own, between the header and its
                // table.
                const k = L.rowsFrom && depth < 3 ? lines.indexOf(L.rowsFrom, j) : -1;
                const late = k > j ? tableRows(lines, k, null, L) : [];
                if (late.length > 0 && !eqHeaderless(late, L)) {
                    items.push({ kind: 'void', line: L, why: 'header' });
                    for (let m = i + 1; m < j; m++) items.push({ kind: 'sep', line: lines[m] });
                    items.push(...structure(lines.slice(j, k), depth));
                    items.push({ kind: 'table', header: L, rows: own(late), rule: null });
                    i = k + late.length;
                    continue;
                }
                // A title led by a separator ("-- ARP Table" between "--"
                // lines, #519) names no column: the rows under it are a
                // table with no header.
                const title = /^(?:-{2,}|={2,}|\*{2,}|#{2,}|~{2,})$/.test(L.tokens[0].text);
                // (Key=value rows take no header, eqHeaderless, #984.)
                const rows = depth < 3 && L.tokens.length >= 2 && !L.notHeader && !title ? tableRows(lines, j, null, L) : [];
                if (rows.length > 0 && !eqHeaderless(rows, L)) {
                    items.push({ kind: 'void', line: L, why: 'header' });
                    for (let k = i + 1; k < j; k++) items.push({ kind: 'sep', line: lines[k] });
                    // A rule line right under the header marks its columns (#513).
                    const rule = j === i + 2 ? lines[i + 1] : null;
                    items.push({ kind: 'table', header: L, rows: own(rows), rule });
                    i = j + rows.length;
                    // A sentence among the rows (prose, #594) is a line of
                    // its own; the rows after it are still the table's.
                    // (It may sit left of the rows: a log line at the
                    // start of the line among indented rows, #560.)
                    while (i < lines.length && lines[i].kind === 'data' && lines[i].indent.length <= rows[0].indent.length && prose(L, lines[i], rows)) {
                        const more = tableRows(lines, i + 1, null, L);
                        if (more.length === 0 || more[0].indent !== rows[0].indent) break;
                        items.push({ kind: 'stmt', line: lines[i] });
                        items.push({ kind: 'table', header: L, rows: own(more), rule, more: true });
                        i += 1 + more.length;
                    }
                    // (A rule of "=" runs marks columns only where the
                    // table's rows run to the end of their block, eqClosed:
                    // a row pushed out of the table, read as a line or
                    // section of its own, keeps the reading of a rule that
                    // marks none, #692. A separator closes the table, but
                    // a line of two runs or more is the next table's rule,
                    // its header read as a row here: that is no close,
                    // #692 review r1008b.)
                    if (rule) rule.eqClosed = i >= lines.length || lines[i].kind === 'blank' || (lines[i].kind === 'sep' && lines[i].tokens.length < 2);
                    // (And its rows are all the table's, those after a
                    // sentence among them too: an "=" rule pairs with its
                    // header over all of them or none, so no part of a
                    // table takes the "=" reading the rest refuses, #692.)
                    if (rule) rule.eqRows = items.filter(it => it.kind === 'table' && it.rule === rule).flatMap(it => it.rows);
                    // (Rows ended by the header again over its rule again,
                    // line for line, indented more than the last row, a
                    // rule of "-" or "~" runs (tableRowsBy's repeated
                    // header): the copy is the header's, read as it is,
                    // and the rows under it the table's still, in its
                    // columns. Read alone, the copy was a line of its
                    // words and the rows under it a table with no header,
                    // split word by word, #1009 review.)
                    while (rule && i + 2 < lines.length && lines[i].raw === L.raw && lines[i + 1].raw === rule.raw && /^[ \t]*(?:-+|~+)(?:[ \t]+(?:-+|~+))+[ \t]*$/.test(rule.raw) &&
                        lines[i].indent.length > rows[rows.length - 1].indent.length) {
                        const more = tableRows(lines, i + 2, null, L);
                        if (more.length === 0 || more[0].indent !== rows[0].indent) break;
                        items.push({ kind: 'void', line: lines[i], why: 'header' });
                        items.push({ kind: 'sep', line: lines[i + 1] });
                        items.push({ kind: 'table', header: L, rows: own(more), rule, more: true });
                        i += 2 + more.length;
                    }
                    continue;
                }
                // In a section's body, it is a line under the section's
                // first line (a continuation line, #581).
                items.push({ kind: 'void', line: L, why: depth > 0 ? 'continuation' : 'other' });
                i++;
                continue;
            }
            // Rows with no header: two or more lines of one shape.
            // (A table is a group: below three levels of sections there is no room.)
            // Rows of one shape (sameShape with the first). The column takes
            // the wider type of its cells (#520).
            const rows = depth < 3 && !L.kv ? tableRows(lines, i, r => r === L || sameShape(r, L)) : [];
            if (rows.length >= 2 && !statementRows(rows)) {
                items.push({ kind: 'table', header: null, rows });
                i += rows.length;
                continue;
            }
            items.push({ kind: 'stmt', line: L });
            i++;
        }
        return items;
    }

    /** blankRunEnd is the index past the blank lines from j (j itself when lines[j] isn't blank). */
    function blankRunEnd(lines, j) {
        while (j < lines.length && lines[j].kind === 'blank') j++;
        return j;
    }

    /**
     * sectionGoesOn reports whether the section started by lines[i], whose
     * start markGoesOn marked, goes on past blank lines to lines[k] (#687):
     * not when the next line is at the section's own indent or less, or
     * starts with the start's first word ("Slot 2" after "Slot 1"'s lines).
     */
    // A line led by decoration only ("**********", "=====", "-- "): a
    // block's banner, never a line of the section before it.
    const DECOR = /^[*=#~_+-]{2,}$/;

    /** startKey is a section start's key across samples: its indent and first word, digits as "#". */
    const startKey = L => `${L.indent}|${(L.tokens[0] ? L.tokens[0].text : '').replace(/\d+/g, '#')}`;

    /**
     * markGoesOn marks the section starts whose section goes on past a
     * blank line (#687, review of #764), on evidence a footer, a banner
     * or the next block can't give: every line of that start (its indent
     * and first word, digits aside), two or more in one sample, has
     * deeper lines under it, then one blank line run, then a deeper data
     * line (or a "|" table's line) led by the same word in each, whose run
     * ends at the next line of that start or the sample's end. A line led
     * by decoration ("**********") never goes on. Where that rule doesn't
     * hold, a section followed by the next line of its start may still go
     * on (goesOnToNext, #769). Sets L.goesOn.
     */
    function markGoesOn(all) {
        const seen = new Map(); // start key → [{L, cont}]
        const index = new Map(); // sample → indentIndex, built once
        const indexOf = lines => {
            if (!index.has(lines)) index.set(lines, indentIndex(lines.filter(y => y.kind !== 'blank' && y.tokens.length)));
            return index.get(lines);
        };
        all.forEach(lines => {
            for (let i = 0; i + 1 < lines.length; i++) {
                const L = lines[i];
                const n = lines[i + 1];
                if (L.kind === 'blank' || L.kind === 'sep' || !L.tokens.length || n.kind === 'blank' || n.indent.length <= L.indent.length) continue;
                let j = i + 1;
                while (j < lines.length && lines[j].kind !== 'blank' && lines[j].indent.length > L.indent.length) j++;
                const k = blankRunEnd(lines, j);
                const N = lines[k];
                let cont = null, next = false, run = null;
                if (k > j && N && N.indent.length > L.indent.length && N.tokens.length) {
                    // (A "|" table's line, or its frame over one.)
                    let f = k;
                    while (f < lines.length && lines[f].kind === 'sep' && !lines[f].pipeVoid) f++;
                    const pipe = !!(lines[f] && (lines[f].pipeItem || lines[f].pipeVoid));
                    const word = N.tokens[0].text;
                    cont = 'x';
                    if ((pipe || (N.kind === 'data' && !DECOR.test(word))) && word !== L.tokens[0].text) {
                        let m = k;
                        while (m < lines.length && lines[m].kind !== 'blank' && lines[m].indent.length > L.indent.length) m++;
                        const after = lines[blankRunEnd(lines, m)];
                        if (!after || startKey(after) === startKey(L)) cont = `${N.indent}|${pipe ? 'pipe' : word.replace(/\d+/g, '#')}`;
                        next = after || null;
                        run = lines.slice(k, m);
                    }
                }
                if (!seen.has(startKey(L))) seen.set(startKey(L), []);
                seen.get(startKey(L)).push({ L, cont, lines, body: lines.slice(i + 1, j), run: cont && cont !== 'x' && next ? run : null, next });
            }
        });
        seen.forEach(list => {
            const c = list[0].cont;
            // (Two or more in one sample: one section in each of two
            // samples can't tell its lines from a footer, review 2 of #764.)
            const perSample = new Map();
            list.forEach(x => perSample.set(x.lines, (perSample.get(x.lines) || 0) + 1));
            if ([...perSample.values()].some(n => n >= 2) && c && c !== 'x' && list.every(x => x.cont === c)) {
                list.forEach(x => (x.L.goesOn = true));
                return;
            }
            goesOnToNext(list, indexOf);
        });
    }

    /**
     * goesOnToNext marks the sections of one start (markGoesOn's list)
     * whose run past the blank line ends at the next section of that
     * start (#769): a line of the start that itself heads deeper lines,
     * the first of them at the same indent as the first under the section
     * going on, and with the same label (or, for lines that aren't label
     * lines, neither one a label line). A footer or a legend comes after
     * the last section, so those lines are that section's by position.
     * The next section may not be the last of its start in its sample: a
     * block led by the start's word and laid out as a section ("Slot
     * summary" over "  Status: 1 failed") can't be told from a real last
     * section by layout, and a run ending at it may be an indented footer
     * ("  Total slots: 2") above it (review r1006b). So with two sections
     * in a sample, the first never goes on by this rule.
     * Nothing is marked where any section of the start has deeper lines
     * past a blank line that don't end at such a line: the last
     * section's, or a footer's; those keep base's reading, and one start
     * read both ways could turn a loud draft silent. Nor where a line out
     * of those runs and of the sections' bodies, at the indent of a run's
     * line, could be read by that line's pattern once it is the
     * section's (the same label, or a line that isn't a label line, or
     * runs whose lines aren't): a footer after the last section that
     * repeats a line of the runs can't be told from one of its lines.
     * indexOf gives a sample's indentIndex, so the check is linear.
     */
    function goesOnToNext(list, indexOf) {
        const runs = list.filter(x => x.run);
        if (!runs.length || list.some(x => x.cont && !x.run)) return;
        // The line ending each run must head a section of the start laid
        // out as the run's own, and not the last of its start in the
        // sample (see above). Layout only: a line that isn't a label line
        // keys as such, whatever its words.
        const byStart = new Map(list.map(x => [x.L, x]));
        const firstKey = x => {
            const y = x.body.find(z => z.kind !== 'blank' && z.tokens.length);
            return y ? `${y.indent}|${y.kv ? 'kv ' + y.kv.label : 'plain'}` : null;
        };
        if (runs.some(x => !byStart.has(x.next) || firstKey(byStart.get(x.next)) === null || firstKey(byStart.get(x.next)) !== firstKey(x))) return;
        const lastOf = new Map(); // sample → its last section of the start
        list.forEach(x => lastOf.set(x.lines, x.L));
        if (runs.some(x => lastOf.get(x.lines) === x.next)) return;
        const at = new Map(); // indent → labels of the runs' lines there (null: a line that isn't a label line)
        runs.forEach(x => x.run.forEach(y => {
            if (y.kind === 'blank' || !y.tokens.length) return;
            if (!at.has(y.indent)) at.set(y.indent, new Set());
            at.get(y.indent).add(y.kv ? y.kv.label : null);
        }));
        // The sections' own lines (bodies and runs), counted per sample to
        // take them out of the sample's counts.
        const seenLine = new Set(), own = new Map();
        list.forEach(x => [x.body, x.run || []].forEach(ys => ys.forEach(y => {
            if (seenLine.has(y) || y.kind === 'blank' || !y.tokens.length) return;
            seenLine.add(y);
            if (!own.has(x.lines)) own.set(x.lines, new Map());
            countLine(own.get(x.lines), y);
        })));
        const none = { n: 0, plain: 0, label: new Map() };
        for (const lines of new Set(list.map(x => x.lines))) {
            const all = indexOf(lines), mine = own.get(lines) || new Map();
            for (const [indent, labels] of at) {
                const a = all.get(indent), m = mine.get(indent) || none;
                if (!a) continue;
                if (labels.has(null) ? a.n > m.n : a.plain > m.plain) return;
                for (const l of labels) if (l !== null && (a.label.get(l) || 0) > (m.label.get(l) || 0)) return;
            }
        }
        runs.forEach(x => (x.L.goesOn = true));
    }

    /** indentIndex counts lines by indent: all, those that aren't label lines, and per label. */
    function indentIndex(lines) {
        const at = new Map();
        lines.forEach(y => countLine(at, y));
        return at;
    }

    function countLine(at, y) {
        if (!at.has(y.indent)) at.set(y.indent, { n: 0, plain: 0, label: new Map() });
        const c = at.get(y.indent);
        c.n++;
        if (y.kv) c.label.set(y.kv.label, (c.label.get(y.kv.label) || 0) + 1);
        else c.plain++;
    }

    function sectionGoesOn(lines, i, k) {
        const L = lines[i];
        const N = k < lines.length ? lines[k] : null;
        if (!N || N.kind === 'blank' || N.indent.length <= L.indent.length) return false;
        // (Only lines of a kind the section's body holds: a "|" table's
        // lines are pipeItem/pipeVoid; a stacked header starts a table.)
        if (N.stack) return false;
        if (N.tokens.length && L.tokens.length && N.tokens[0].text === L.tokens[0].text) return false;
        return true;
    }

    // A label and its colon at the start of a line: words starting with a
    // letter, the colon followed by a space or the end of the line.
    const LABEL_COLON = /^[ \t]*[A-Za-z][A-Za-z0-9 ()/_.,'+-]*?[ \t]?:(?=[ \t]|$)/;

    /** colonAt is the column of a line's label colon, or -1. */
    function colonAt(L) {
        if (L.colonAt === undefined) {
            const m = L.raw.match(LABEL_COLON);
            L.colonAt = m ? m[0].length - 1 : -1;
        }
        return L.colonAt;
    }

    /** colonLabel is the label before a line's label colon (colonAt ≥ 0). */
    const colonLabel = L => L.raw.slice(0, colonAt(L)).trim();

    /**
     * alignRuns is, per line, how many lines the run of consecutive label
     * lines with their colon in its column holds (0 for a line with no
     * label colon). Labels right-aligned on the colon come three or more
     * at a time; two lines can line up by chance (#515). A run ends where
     * one of its labels comes again after another label: labels repeated
     * under each parent ("VRF:" over "Peer:" and "AS :" per peer) are real
     * nesting. A label on consecutive lines ("Tagged Ports:" continued) is
     * one list and doesn't end the run. So is
     * a run whose first line is shallower than the rest and whose own
     * label ends it ("Interface:" over aligned "Speed:", "Mode :" per
     * interface, the last one too): that line is 1, so it can start a
     * section.
     */
    function alignRuns(lines) {
        const out = new Array(lines.length).fill(0);
        const runs = [];
        for (let i = 0; i < lines.length;) {
            let j = i + 1;
            if (colonAt(lines[i]) >= 0) {
                const seen = new Set([colonLabel(lines[i])]);
                while (j < lines.length && colonAligned(lines[j - 1], lines[j]) &&
                    (colonLabel(lines[j]) === colonLabel(lines[j - 1]) || !seen.has(colonLabel(lines[j])))) seen.add(colonLabel(lines[j++]));
                runs.push([i, j]);
            }
            for (let k = i; k < j; k++) out[k] = colonAt(lines[i]) >= 0 ? j - i : 0;
            i = j;
        }
        const key = L => `${L.indent}|${colonLabel(L)}`;
        const shallow = ([i, j]) => lines.slice(i + 1, j).every(L => L.indent.length > lines[i].indent.length);
        const heads = new Set(runs.filter(([i, j]) => j < lines.length && colonAligned(lines[j - 1], lines[j]) && key(lines[j]) === key(lines[i]) && shallow([i, j]))
            .map(([i]) => key(lines[i])));
        runs.forEach(r => {
            if (r[1] - r[0] >= 3 && heads.has(key(lines[r[0]])) && shallow(r)) out[r[0]] = 1;
        });
        return out;
    }

    /**
     * colonCols is the columns of a label line's label colons: its first
     * (colonAt), then each later ":" after a letter or ")" (spaces
     * between them allowed) and before a space or the line's end, so a
     * second column of labels ("Used:", "Packet - Total   :") counts and
     * a colon inside a value ("scale:8M", "00:37:36") doesn't. [] for a
     * line with no label colon.
     */
    function colonCols(L) {
        if (!L.colonCols) {
            const first = colonAt(L);
            L.colonCols = first < 0 ? [] : [first];
            if (first >= 0) for (const m of L.raw.slice(first + 1).matchAll(/[A-Za-z)] *:(?= |$)/g)) L.colonCols.push(first + 1 + m.index + m[0].length - 1);
        }
        return L.colonCols;
    }

    /** valueAt is the column where the value after a label line's first colon starts, or -1. */
    function valueAt(L) {
        const c = colonAt(L);
        if (c < 0) return -1;
        const m = L.raw.slice(c + 1).match(/^\s+(?=\S)/);
        return m ? c + 1 + m[0].length : -1;
    }

    /**
     * paddedLabels: the label: value line lines[i] (kvOf) and the deeper
     * lines under it are one block of labels right-aligned on its colons (#515), not a
     * section, even when the run of aligned labels is too short for
     * alignRuns (two lines can line up by chance). Each deeper line, up to
     * a blank line or one no deeper than lines[i], is a label: value line with
     * every label colon in one of lines[i]'s colon columns and a value;
     * and the first (n) shows it is padding:
     *  - n and lines[i] share two or more colon columns (two columns of
     *    labels: "Main Pool Total:  9196 Used: …" over " Aux Pool Total:
     *    62 Used: …");
     *  - n's colon is in one of lines[i]'s later colon columns (a right
     *    column running on below the left one); or
     *  - n's value starts where lines[i]'s does, and so does the value of
     *    the line before or after them at lines[i]'s indent, a label line
     *    with its colon elsewhere (a block of labels whose values start in
     *    one column: " LACP Status:     Disabled", " Ingress Rate Limit:
     *    Disabled", "  Egress Rate Limit:  Disabled").
     * A heading with no value ("MAC address information:"), a child line
     * whose colon matches its parent's once per parent ("Interface: Gi1"
     * over "  Address: …"), and a section whose other lines aren't
     * aligned ("Temp default-gateway addr:" over "Next timer fires
     * after:" and "Retry count:") stay sections.
     */
    function paddedLabels(lines, i) {
        const L = lines[i];
        const n = lines[i + 1];
        const cols = colonCols(L);
        if (!n || !L.kv || cols.length === 0 || valueAt(L) < 0) return false;
        let j = i + 1;
        for (; j < lines.length && lines[j].kind !== 'blank' && lines[j].indent.length > L.indent.length; j++) {
            const c = colonCols(lines[j]);
            if (!lines[j].kv || c.length === 0 || valueAt(lines[j]) < 0 || !c.every(x => cols.includes(x))) return false;
        }
        const nc = colonCols(n);
        if (nc.filter(x => cols.includes(x)).length >= 2 || cols.indexOf(nc[0]) > 0) return true;
        if (valueAt(n) !== valueAt(L)) return false;
        const sibling = k => k >= 0 && k < lines.length && lines[k].kind !== 'blank' && lines[k].indent === L.indent && colonAt(lines[k]) >= 0 &&
            colonAt(lines[k]) !== colonAt(L) && valueAt(lines[k]) === valueAt(L);
        return sibling(i - 1) || sibling(j);
    }

    /** colonAligned: L and n are label lines with their colons in one column (labels right-aligned, #515). */
    function colonAligned(L, n) {
        return colonAt(L) >= 0 && colonAt(L) === colonAt(n);
    }

    /**
     * labelHeaderRows is the rows under a "Label:" line lines[i] whose
     * value is a row of column names (#515): two or more words after the
     * colon, no digit, and two or more of them starting or ending where a
     * word of the first row does. [] when it is no such header: also when
     * its value differs between blocks ("Members:  Alpha Team   Beta
     * Team", then "Gamma Team   Delta Team"), or the line holds two or
     * more "label: value" pairs with a value each ("Mode: access   State:
     * up").
     */
    function labelHeaderRows(lines, i) {
        const L = lines[i];
        const col = colonAt(L);
        if (col < 0 || L.labelVaries) return [];
        const ps = pairsOf(L.raw);
        if (ps && ps.filter(p => p.value !== '').length >= 2) return [];
        const value = L.tokens.filter(t => t.start > col);
        // Column names: words (a bracketed unit may follow one), two or
        // more of them words of two letters, in two or more cells (set
        // apart by two or more spaces: "from boo to donkey" is a value).
        if (value.length < 2 || value.filter(t => isAnchor(t.text)).length < 2 || !value.every(t => /^[A-Za-z(]/.test(t.text))) return [];
        if (value.filter((t, k) => k === 0 || t.start - value[k - 1].end >= 2).length < 2) return [];
        const rows = tableRows(lines, i + 1);
        if (rows.length === 0) return [];
        // No row holds a header word where it is (the line is no header).
        if (rows.some(r => r.tokens.some(t => value.some(h => h.text === t.text && overlap(h, t) > 0)))) return [];
        return aligned({ tokens: value }, rows[0]) ? rows : [];
    }

    /**
     * rowShape is what rows of one headerless table share. Rows of three or
     * more words led by a value share their word count: a cell that is a
     * word in one row and a number in the next is the same column (#520).
     * Other rows share every word's type, as before: "MTU 1500" and "Type
     * 1GbT" are label value lines, and "ipv6-address: unknown" is a label
     * (its first word ends in ":"), not a table.
     */
    function rowShape(r) {
        const t0 = r.tokens[0].text;
        if (/\d/.test(t0) && !/:$/.test(t0) && r.tokens.length >= 3) return `v|${r.tokens.length}`;
        return 'w|' + r.tokens.map(t => tokType(t.text)).join(',');
    }

    /**
     * statementRows: rows of one shape with no header that are lines of
     * two or more statements, not a table (#601): led by a word, one space
     * between all their words (no column), and their words with no digit,
     * in two or more places, all follow from the first and differ between
     * rows ("NAT from <a> to <b>" / "flags idle <t> timeout <t>"). Such
     * words are each statement's literal text, never a column's values.
     */
    function statementRows(rows) {
        if (!rowShape(rows[0]).startsWith('w|') || rows.some(r => chunksOf(r).length > 1)) return false;
        const n = rows[0].tokens.length;
        const words = [...Array(n).keys()].filter(k => rows.every(r => !/\d/.test(r.tokens[k].text)));
        if (words.length < 2 || words[0] !== 0) return false;
        const skeletons = new Map(); // first word → the words with no digit
        for (const r of rows) {
            const sk = words.map(k => r.tokens[k].text).join(' ');
            const was = skeletons.get(r.tokens[0].text);
            if (was !== undefined && was !== sk) return false;
            skeletons.set(r.tokens[0].text, sk);
        }
        // Every such word changes with the first: a word the same in every
        // row ("dev", "is") is a table's connecting word, its other words
        // values.
        return skeletons.size >= 2 && words.every(k => new Set(rows.map(r => r.tokens[k].text)).size >= 2);
    }

    /**
     * sameShape: two rows of one headerless table. Their rowShape is the
     * same, and rows led by a value also have the same first word type and
     * differ in the type of at most a third of their words, so "1 Active
     * Layer 3 Call(s)" and "CCB:callid=97E3, sapi=0, ces=0, ..." stay apart.
     */
    function sameShape(a, b) {
        if (rowShape(a) !== rowShape(b)) return false;
        if (!rowShape(a).startsWith('v|')) return true;
        const ta = a.tokens.map(t => tokType(t.text));
        const tb = b.tokens.map(t => tokType(t.text));
        return ta[0] === tb[0] && ta.filter((t, k) => t !== tb[k]).length * 3 <= ta.length;
    }

    /**
     * loneRow: line R, between rows P and N of a table under header H, is
     * a one-word line inside the table (#593: "TG_Two" between "TG_One
     * TG_One" and "TG_Three  TG_Three"), not the table's end: the row after
     * it heads no second table. It is a row with its first cell alone:
     * structure() gives it a line of its own that reads its word as a
     * value (#917 item 1: as its literal text it gave the sample's row no
     * record, and TTP's "\d+" in that literal ate an unseen "Gi1/0/18"
     * in silence). Its word starts where P's and N's first words do, under
     * the header's first cell and ending before its second (H has two or
     * more cells); it is no label ("Uplinks:"), rule or legend. By
     * position only: the kinds of its letters tell nothing (#917 item 4,
     * "mgmt" or "lo" among "Gi1/0/1" rows was a title before, and read a
     * row's values under its name), nor the text it shares with P's or N's
     * first word (review r938b: "Po36" over "Po36  264  edge  lab" was
     * left a line of "info" and lost an unseen "Po3"; "fab0" alone under
     * "fab0  ge-0/1/0  Up" is now a value too, at worst a duplicate). N holds two or more
     * words at R's indent: a one-word line at the end of the rows is left
     * as it was.
     */
    function loneRow(R, H, P, N, slack) {
        if (!R || !P || !N || !H || R.tokens.length !== 1 || R.kv || R.legend || (R.kind !== 'text' && R.kind !== 'data')) return false;
        if (N.kv || N.legend || N.tokens.length < 2 || (N.kind !== 'text' && N.kind !== 'data') || P.tokens.length < 1) return false;
        const cells = headerCells(H);
        const w = R.tokens[0];
        if (cells.length < 2 || R.indent !== P.indent || N.indent !== R.indent || w.start !== P.tokens[0].start || w.start !== N.tokens[0].start) return false;
        if (w.start < cells[0].start - 1 || w.end >= cells[1].start - (slack ? 0 : 1) || /:$|^[-=*#~_.+|]+$/.test(w.text)) return false;
        return true;
    }

    /** headerBody is a line's indent and words, one space apart. */
    const headerBody = L => `${L.indent}|${L.body.replace(/\s+/g, ' ')}`;

    /**
     * secondHeader: line k, among the rows of header H (its first row at
     * j0), is the header of a second table that follows the first with no
     * blank line between them (#557 1c/P1: "Vlan  Ports" under the rows of
     * "Port  State  Speed"), not one more row. Read as a row, the second
     * table's rows took the first one's names (port "10", state "Gi0/1").
     * It needs all of:
     * 1. Column names: two or more words with no digit, each starting with
     *    a capital letter, at H's indent; no label, legend or rule.
     * 2. Rows of its own: one or more rows right under it (past rule
     *    lines) at its indent, lined up with it.
     * 3. None of its words is a word of a row above or below it: a column
     *    name is no value.
     * 4. Every column differs: in each place, the words of the rows below
     *    are of kinds no column holds together with those of the rows
     *    above (kindsFit: "10" under "Gi0/1", "Gi0/1" under "up").
     * 5. It is no row of H's columns: a rule line is under it, or it recurs
     *    (twice or more in the samples, with other lines after it), or a
     *    word of it starts where no word of H or a row above does.
     * A digit-free row among rows like it ("Carol  Owner  Core" among
     * "alice  admin  hq1") fails 4 and stays a row (review of #697), and
     * so do a capitalised row whose first word is of another kind
     * ("Loopback  Up  Up" under "Gi0/2  down  down") and a row with a blank
     * last cell ("Loopback  Up"), in one sample or in every one (reviews
     * of #754). With only one sample and no rule line, a second header
     * whose words sit under the first's is not told from such a row: base's
     * reading is kept.
     */
    function secondHeader(lines, H, j0, k, recurring) {
        const X = lines[k];
        if (X.kind !== 'text' || X.legend || X.kv || X.emptyLabel || X.tokens.length < 2 || X.indent !== H.indent) return false;
        if (!X.tokens.every(t => /^[A-Z][A-Za-z]/.test(t.text))) return false;
        const above = lines.slice(j0, k).filter(r => r.tokens.length >= 2);
        let m = k + 1;
        let rule = false;
        while (m < lines.length && lines[m].kind === 'sep') {
            m++;
            rule = true;
        }
        const below = [];
        for (; m < lines.length; m++) {
            const r = lines[m];
            if ((r.kind !== 'data' && r.kind !== 'text') || r.kv || r.legend || r.tokens.length < 2 || r.indent !== X.indent || !aligned(X, r)) break;
            below.push(r);
        }
        if (above.length === 0 || below.length === 0) return false;
        const words = new Set(X.tokens.map(t => t.text));
        if (above.concat(below).some(r => r.tokens.some(t => words.has(t.text)))) return false;
        const n = X.tokens.length;
        // Every column differs: the words in each place of the rows below
        // are of kinds no column holds together with those of the rows
        // above ("10" under "Gi0/1", "Gi0/1" under "up"). A row with blank
        // cells ("Loopback  Up" under "Gi0/2  down  down") has a cell of
        // its column's kind.
        const kinds = (rs, q) => new Set(rs.filter(r => r.tokens.length > q).map(r => kindOf(r.tokens[q].text)));
        const differ = [...Array(n).keys()].every(q => kinds(above, q).size > 0 && kinds(below, q).size > 0 && !kindsFit(kinds(above, q), kinds(below, q)));
        if (!differ) return false;
        // And it is no row of H's columns: a rule line is under it, it
        // recurs (twice or more in the samples, with other lines after it),
        // or a word of it starts where no word of H or a row above does.
        const rec = recurring.get(headerBody(X));
        const recurs = !!rec && rec.n >= 2 && rec.next.size >= 2;
        const starts = new Set(above.concat([H]).flatMap(r => r.tokens.map(t => t.start)));
        return rule || recurs || X.tokens.some(t => !starts.has(t.start));
    }

    /**
     * tableRows is the run of table rows from index j: data lines, not
     * label: value, at one indent, not starting a section, and each one
     * fits (when given) — the run stops at the first that doesn't, so a
     * caller that keeps only rows of one shape doesn't walk the whole run
     * from every line (#523).
     */
    // A table's rows that rule F (inRuns, below) carried past an indent
    // count only when they run to the table's end: a blank line, a rule
    // line, a header repeated over its rule, or the input's end. Ended
    // by a data line the rule refused (a word poking out of its run),
    // the table is read as it was without the rule: never that line
    // alone as a record of its words, silent (#1009).
    function tableRows(lines, j, fits, head) {
        const rows = tableRowsBy(lines, j, fits, head, false);
        if (!rows.byRuns) return rows;
        const x = lines[rows.end], y = lines[rows.end + 1];
        if (!x || x.kind === 'blank' || x.kind === 'sep' || (y && y.kind === 'sep')) return rows;
        return tableRowsBy(lines, j, fits, head, true);
    }
    function tableRowsBy(lines, j, fits, head, noRuns, noLead) {
        const rows = [];
        // (The one-word rows it ran past, loneRow: rows of the run that are
        // no rows of the table; structure() gives them to the void group.)
        rows.lone = new Set();
        rows.lead = new Set();
        // Under a header, a row indented under the first column's header
        // cell (its first word ends before the second cell), lined up with
        // the header, is one more row (an inventory's
        // "  CPU", "    Xcvr 0" under "Item  Version  Part number …",
        // #513).
        // (Lined up: two of its words start or end where header words do,
        // or each of its cells after the first starts where one does:
        // "  Fan Tray 0      fan-ctrl-0 0, Front to Back …".)
        const cells = head ? headerCells(head) : [];
        const starts = new Set(head ? head.tokens.map(t => t.start) : []);
        const lined = r => aligned(head, r) || (chunksOf(r).length >= 2 && chunksOf(r).slice(1).every(ch => starts.has(ch[0].start)));
        // It has two or more cells (chunks two spaces apart): a sentence
        // under a row ("    Neighbor is up for 5w0d") is no row. (Such a row may have no digit: "  CPU   BUILTIN
        // BUILTIN   FPC CPU".)
        const nested = r => cells.length >= 2 && (r.kind === 'data' || (r.kind === 'text' && !r.legend)) && !r.kv && r.tokens.length >= 2 &&
            r.indent.length > head.indent.length && r.tokens[0].end < cells[1].start - 1 && chunksOf(r).length >= 2 && lined(r);
        // Under a header of three or more cells, an indented row whose
        // first cell is empty is one more row (#966, #925.2: an RX-PKTS
        // or PEER column left blank on a row): each of its cells starts
        // exactly where a header cell after the first starts (or, a
        // right-aligned value, ends exactly where one ends), and the row
        // above has a value in each of those columns. (A RouterOS ";;;"
        // line under its row fills the columns that row left empty, so it
        // stays out; a line off the header's cell starts stays nested.
        // Each of its cells is one word: a cell of words one space apart,
        // "no link" under "Tx Bytes", may be one value or two, and the
        // header's columns don't tell, #923.)
        // (It has three cells or more and fills every column past the
        // first that the row above fills: a total line mid-table,
        // "Aggregate  1993" or "Total  187", fills fewer, and so does a
        // line that leaves empty a cell the row above fills, #1038 review
        // r1038a. A total line filling them all is laid out as such a
        // row, and is read as one, #973.)
        // All or nothing: where the rows stop at a line that looks like
        // one (indented, its first word past the first header cell) and
        // isn't read as one, the table is read as before, never cut in
        // two there (noLead); and such a line anywhere in the input that
        // the rule can't place turns it off for the whole input
        // (leadReading, see heuristicTemplate), so no table of one sample
        // is read by it while a table of another is read as before.
        const cellAt = ch => { const k = cells.findIndex(c => c.start === ch[0].start); return k >= 0 ? k : cells.findIndex(c => c.end === ch[ch.length - 1].end); };
        const fills = (a, k) => a.tokens.some(t => t.end > cells[k].start && (k + 1 === cells.length || t.start < cells[k + 1].start));
        const leadLike = r => !!r && head && cells.length >= 3 && r.kind !== 'blank' && r.tokens.length >= 1 && r.indent.length > head.indent.length && r.tokens[0].start > cells[0].end;
        const placed = (r, a) => !!a && cells.length >= 3 && (r.kind === 'data' || r.kind === 'text') && !r.kv && r.tokens.length >= 2 &&
            r.indent.length > head.indent.length && r.tokens[0].start > cells[0].end &&
            chunksOf(r).length >= 3 && chunksOf(r).every(ch => ch.length === 1 && cellAt(ch) >= 1 && fills(a, cellAt(ch))) &&
            cells.every((c, k) => k === 0 || !fills(a, k) || chunksOf(r).some(ch => cellAt(ch) === k));
        // (Never under a row it placed: lines lined up under the header's
        // later cells, one under another, may be a table of their own,
        // its header words and rows ("Peer  Cost" over "r1  5"), as well
        // as rows with an empty first cell, #1038 review r1038a.)
        const leadSet = new Set();
        const emptyLead = (r, a) => {
            if (noLead || (leadReading && !leadReading.on)) return false;
            if (!leadSet.has(a) && placed(r, a)) {
                rows.byLead = true;
                leadSet.add(r);
                if (leadReading) {
                    leadReading.hit = true;
                    if (leadReading.miss) throw new LeadOff(leadReading);
                    if (!leadReading.heads.has(head.raw)) leadReading.heads.set(head.raw, { ind: head.indent.length, end: cells[0].end, starts: new Set(cells.slice(1).map(c => c.start)), ends: new Set(cells.slice(1).map(c => c.end)) });
                }
                return true;
            }
            if (leadLike(r)) leadMiss();
            return false;
        };
        // (A row of one word, its other cells empty, between two rows of
        // the run: loneRow, #593.)
        // (One-word rows before the run's first row, #875: N is the
        // first row of two or more words after them, and stands for P
        // too right under the header. Read as no table, the header lost
        // its rows and its columns their names, "col1" and "value_2".)
        const firstRow = k => {
            let m = k + 1;
            while (m < lines.length && lines[m].tokens.length === 1 && lines[m].indent === lines[k].indent) m++;
            return m < lines.length && m - k <= 8 && loneRow(lines[m - 1], head, lines[m], lines[m], true) ? lines[m] : null;
        };
        const lone = (r, k) => {
            if (!head) return false;
            // (Mid-table, a row of one word stands alone between two rows
            // as before: a run of them there is left as it was.)
            // (A full row read yet: the leading one-word rows come first.)
            const full = rows.length > rows.lead.size;
            const N = full ? lines[k + 1] : firstRow(k);
            const P = full ? rows[rows.length - 1] : N;
            // (A row of the table's, read as a record, may end a space
            // before the second header cell, "zzpr3" under "Fan
            // RX-BYTES": a void line takes no such word, #593.)
            const slack = !full || rows.lead.size > 0;
            if (loneRow(r, head, P, N, slack) && !(fits && !fits(N)) && !prose(head, N, full ? rows : [N])) return true;
            // (In a table that starts with one-word rows, so read with a
            // line of the first cell alone, so are one-word rows at its
            // end, up to a blank line or the end of the input: "poev2"
            // after the last full row; and a run of them between two full
            // rows, "gxdm2", "gxme3". Left out, that line would read them
            // as rows of no table.)
            if (!full || !rows.lead.size) return false;
            let m = k + 1;
            while (m < lines.length && lines[m].kind !== 'blank' && lines[m].tokens.length === 1 && lines[m].indent === r.indent) m++;
            if (m === lines.length || lines[m].kind === 'blank') return loneRow(r, head, P, P, true);
            const M = lines[m];
            return m - k <= 8 && loneRow(r, head, P, M, true) && !(fits && !fits(M)) && !prose(head, M, rows);
        };
        // Under a header with a rule line of two or more runs of "-" or
        // "~" right under it, rows at other indents are rows of one table
        // when their first words end in one place and each of their
        // words sits wholly inside one run: a right-aligned first column
        // over a row with a cell empty ("    5695" and "  765572 Sun Apr
        // 27 …" under "------ -----…"), #1009. By positions only.
        const R0 = head && j >= 2 && lines[j - 2] === head ? lines[j - 1] : null;
        const dashRule = !!R0 && R0.kind === 'sep' && R0.tokens.length >= 2 && R0.tokens.every(t => /^(?:-+|~+)$/.test(t.text));
        const runs = !noRuns && dashRule ? R0.tokens : null;
        const inRun = w => runs.some(t => w.start >= t.start && w.end <= t.end);
        // (Never a line over a rule line: a header repeated further
        // down, "  Count  Vlan …" over "-------  -----…", is no row.)
        // (By the line's index, ia and ib: lines[ia] is a, #1009 review
        // r1015b, never a search of the lines for it, once a row.)
        const overRule = i => { const x = lines[i + 1]; return !!x && x.kind === 'sep'; };
        const inRuns = (a, b, ia, ib) => !!runs && (a.kind === 'data' || a.kind === 'text') && (b.kind === 'data' || b.kind === 'text') && !a.kv && !b.kv &&
            a.tokens.length >= 2 && b.tokens.length >= 2 && a.tokens[0].end === b.tokens[0].end && a.tokens.every(inRun) && b.tokens.every(inRun) && !overRule(ia) && !overRule(ib);
        // (rows[0] is lines[j0]: rows are lines[j] in order from here.)
        const j0 = j;
        // (A first row under the header that looks like a row with an
        // empty first cell has no row above it to place it by: a known
        // limit, it turns the #966 reading off for the input.)
        if (leadLike(lines[j0])) leadMiss();
        while (j < lines.length) {
            const r = lines[j];
            if (lone(r, j)) {
                rows.push(r);
                // (Before the first row, one is a row of the table, its
                // first cell filled and the rest empty, read as a record
                // as any row is: never a void line of its text, which
                // would leave the sample's record out and read an unseen
                // one-word row as nothing.)
                // (Nor, in such a table, is one further down: the
                // table's line of the first cell alone reads it.)
                if (rows.length - 1 === rows.lead.size || rows.lead.size) rows.lead.add(r);
                else rows.lone.add(r);
                j++;
                continue;
            }
            if ((r.kind !== 'data' && !(rows.length && (nested(r) || emptyLead(r, rows[rows.length - 1])))) || r.kv || r.tokens.length < 2) break;
            if (fits && !fits(r)) break;
            // (A sentence after a row is no row: prose, #594.)
            if (head && rows.length && prose(head, r, rows)) break;
            // (A right-aligned row continues the run; under a header, one
            // of two or more cells: "Input/output error" over file sizes is
            // no header to read them by.)
            const right = (a, b) => (!head || cells.length >= 2) && rightAligned(a, b);
            // (So does a marked row beside an unmarked one, markedRow: the
            // mark sits in the space before the column, "!eth1" over "
            // eth2", #916 item 3. By positions, never by the words' kinds
            // or lengths.)
            const marks = (a, b) => markedRow(a, b) || markedRow(b, a);
            if (rows.length && r.indent.length !== rows[0].indent.length && !right(rows[0], r) && !marks(rows[0], r) && !nested(r) && !(head && rows.length && emptyLead(r, rows[rows.length - 1])) && !(inRuns(rows[0], r, j0, j) && (rows.byRuns = true))) break;
            // (Under a rule line of "-" or "~" runs, R0, a line indented
            // more after a row, over a rule line, is a header repeated
            // further down, no nested line: the row before it is still the
            // table's, "  Type7   Tx Bytes …" after " 554353   Sep 26 …",
            // #1009 review. That header ends the rows there.)
            // (Its rule line is R0's again, run for run and mark for mark:
            // a line of other runs, or of "=" runs over the same spans,
            // under a row, a banner closing the table or a line of it,
            // keeps the row the table's, #1003.)
            const reRule = i => { const x = lines[i + 1]; return !!x && x.kind === 'sep' && x.tokens.length === R0.tokens.length && x.tokens.every((t, k) => t.start === R0.tokens[k].start && t.end === R0.tokens[k].end && t.text === R0.tokens[k].text); };
            if (dashRule && rows.length && reRule(j) && r.indent.length > rows[rows.length - 1].indent.length) break;
            const n = lines[j + 1];
            if (n && n.kind !== 'blank' && n.indent.length > r.indent.length && !right(r, n) && !markedRow(r, n) && !nested(n) && !(head && emptyLead(n, r)) && !(dashRule && reRule(j + 1)) && !(inRuns(r, n, j, j + 1) && (rows.byRuns = true))) break;
            rows.push(r);
            j++;
        }
        // (Nor as a table's last row: a footer or a total under the
        // columns, "        Total  2", ends a table as such a row may, and
        // positions don't tell them apart, #1038 review r1038a.)
        const leadLast = rows.length > 0 && leadSet.has(rows[rows.length - 1]);
        if (rows.byLead && leadReading) for (const x of rows) if (leadSet.has(x)) leadReading.placed.add(lineKey(x));
        if (rows.byLead && (leadLast || leadLike(lines[j]) || (lines[j] && lines[j].kind !== 'blank' && leadLike(lines[j + 1])))) {
            leadMiss();
            return tableRowsBy(lines, j0, fits, head, noRuns, true);
        }
        // (One-word rows with no row after them are no table.)
        if (rows.every(x => rows.lone.has(x) || rows.lead.has(x))) rows.length = 0;
        rows.end = j;
        return rows;
    }

    /** lowerWords: most of a line's words are lowercase words (a sentence's). */
    const lowerWords = L => L.tokens.filter(t => /^[a-z][a-z'-]*[.,;:!?]?$/.test(t.text)).length * 2 > L.tokens.length;
    /** sentences: a line reads as text: most of its words are lowercase, or a sentence ends in it ("NO WARRANTY.  You can …"). */
    const sentences = L => lowerWords(L) || L.tokens.some((t, k) => k + 1 < L.tokens.length && /[a-z]{2}[.!?]$/i.test(t.text) && /^[A-Z][a-z]/.test(L.tokens[k + 1].text));

    /**
     * prose: line r under header head is a sentence, not a row of its
     * table (#594): the header has two or more cells, and r is one run of
     * single-spaced words (no two-space gap), five or more and more than
     * the header has cells, most of them lowercase words ("Session state
     * is UP and using echo function with 50 ms interval."), under a
     * header that isn't text itself (sentences: license text read as a
     * header and its rows stays as it was). A row whose long first cell
     * pushes its columns together ("Port-channel100 copper link to the
     * core switch") is no sentence: its first word holds a digit (but
     * for a log line's clock, #560), or it
     * starts where the header's first column does and looks like the
     * first word of the rows before it (each of rows).
     */
    function prose(head, r, rows) {
        const n = r.tokens.length;
        const cells = headerCells(head);
        if (cells.length < 2 || n < 5 || n <= cells.length || chunksOf(r).length >= 2 || sentences(head)) return false;
        const first = r.tokens[0];
        // A log line's clock may lead it ("17:20:06 echo: … login failure
        // for user admin from …", #560).
        if (/\d/.test(first.text) && wordClass(first.text) !== 'clock') return false;
        if (rows && rows.length && first.start === cells[0].start && rows.every(x => x.tokens[0].start === first.start && looks(x.tokens[0].text) === looks(first.text))) return false;
        return lowerWords(r);
    }

    /** looks is what a word looks like: its value type and the case of its first letter ("alpha" and "charlie-long-name" look alike, "Session" doesn't). */
    const looks = t => tokType(t) + '|' + (/^[A-Z]/.test(t) ? 'A' : /^[a-z]/.test(t) ? 'a' : t[0]);

    // A number: digits, maybe signed, with ".", "," or ":" in them.
    const NUMBER_WORD = /^-?\d[\d.,:]*$/;

    /**
     * rightAligned: rows a and b, at different indents, start with a
     * number (or a name with a digit, when their third words line up too)
     * right-aligned in one column (their first words end in one
     * place and their second words start or end in one place): "    7 root" and
     * "  145 daemon" are rows of one table, not a section over a deeper
     * line (#520).
     */
    function rightAligned(a, b) {
        if (a.indent === b.indent || a.tokens.length < 2 || b.tokens.length < 2 || a.tokens[0].end !== b.tokens[0].end) return false;
        // Rows hold another value: a number before a label ("      1831055
        // multicast packets", "            0   unicast packets") is a
        // counter line, not a row.
        const values = L => L.tokens.filter(t => /\d/.test(t.text)).length >= 2;
        if (!values(a) || !values(b)) return false;
        const at = k => a.tokens[k].start === b.tokens[k].start || a.tokens[k].end === b.tokens[k].end;
        if (!at(1)) return false;
        if (NUMBER_WORD.test(a.tokens[0].text) && NUMBER_WORD.test(b.tokens[0].text)) return true;
        // A right-aligned name ("  Te0/0/0/1", "        BE1"): its third
        // words line up too.
        return a.tokens.length >= 3 && b.tokens.length >= 3 && /\d/.test(a.tokens[0].text) && /\d/.test(b.tokens[0].text) && at(2);
    }

    // ------------------------------------------------------ table columns

    /**
     * rowColumns is the columns of a table's rows: the spans where every row
     * has a space between them, or, when every row has the same number of
     * words but the gaps give another number of columns, the word positions
     * (byPosition).
     */
    function rowColumns(rows) {
        const width = Math.max(...rows.map(r => r.raw.length));
        let cols = [];
        let cur = null;
        for (let p = 0; p <= width; p++) {
            const filled = rows.some(r => p < r.raw.length && !/\s/.test(r.raw[p]));
            if (filled && !cur) cur = { start: p, end: p + 1 };
            else if (filled) cur.end = p + 1;
            else if (cur) {
                cols.push(cur);
                cur = null;
            }
        }
        // Every row with the same number of words, but the gaps give another
        // number of columns: the columns are the word positions.
        const n = rows[0].tokens.length;
        const byPosition = rows.every(r => r.tokens.length === n) && cols.length !== n;
        if (byPosition) {
            cols = Array.from({ length: n }, (_, k) => ({
                start: Math.min(...rows.map(r => r.tokens[k].start)),
                end: Math.max(...rows.map(r => r.tokens[k].end)),
            }));
        }
        return { cols, byPosition };
    }

    const overlap = (a, b) => Math.max(0, Math.min(a.end, b.end) - Math.max(a.start, b.start));
    const gap = (a, b) => Math.max(0, b.start - a.end, a.start - b.end);

    // The most header lines a stacked header may have.
    const MAX_STACK = 8;

    /**
     * findStack finds a table header stacked over two or more lines whose
     * top line is lines[i] (#508): lines with no digit that aren't label:
     * value lines (separator lines may come between and under them), then
     * table rows with a digit. The bottom header line has two or more words
     * and lines up with the first row, as a one-line header must (aligned).
     * Every line above it must sit over the rows' columns (stackLineFits),
     * so a banner or a label value line above a table stays a line of its
     * own. No header line holds a ":", a ";" or a ".." run (a label: value,
     * comment or dot leader line) or a word glued to "," (a sentence,
     * #518), and no line above the bottom one reads
     * differently where it occurs again (bodies: a value, which promoteText
     * makes data). Returns {lines, headers, span}, lines being the header and
     * separator lines in order, or null.
     */
    function findStack(lines, i, bodies, vary) {
        if ((lines[i].kind !== 'text' && !markLine(lines[i])) || lines[i].legend || lines[i].emptyLabel) return null;
        // A line in a run of its own shape after a data line or one that
        // varies ("user-group ReadWrite", then "auth-protocol sha" and
        // "priv-protocol aes") is no header (#518).
        const P = i > 0 ? lines[i - 1] : null;
        if (P && (P.kind === 'data' || (bodies && P.kind === 'text' && varies(P, bodies))) && P.indent === lines[i].indent && P.tokens.length === lines[i].tokens.length && !P.kv && sameStarts(P, lines[i])) return null;
        let j = i;
        while (j < lines.length && j - i < MAX_STACK && ((lines[j].kind === 'text' && !lines[j].legend) || lines[j].kind === 'sep')) j++;
        // (A line of lone "#" marks over or under the words is a header
        // line too, #818: "Port" over "#" is "port_nr", never "port".)
        const headers = lines.slice(i, j).filter(l => l.kind === 'text' || markLine(l));
        const texts = headers.filter(l => l.kind === 'text');
        const bottom = texts[texts.length - 1];
        if (headers.length < 2 || !bottom || bottom.tokens.length < 2) return null;
        if (!lines[j] || !lines[j].hasDigit) return null;
        if (headers.some(h => /[:;]|\.\./.test(h.body) || h.tokens.some(t => /,$/.test(t.text)))) return null;
        if (bodies && texts.slice(0, -1).some(h => varies(h, bodies))) return null;
        if (vary && texts.some(vary)) return null;
        const rows = stackRows(lines, j);
        if (rows.length === 0 || !aligned(bottom, rows[0])) return null;
        const { cols } = rowColumns(rows);
        const rowIndent = rows[0].indent.length;
        if (!headers.filter(h => h !== bottom).every(h => stackLineFits(h, cols, rowIndent))) return null;
        return { lines: lines.slice(i, j), headers, span: j - i };
    }

    /** markLine: a separator line of lone "#" marks only ("         #"), a stacked header line's (#818). */
    const markLine = L => L.kind === 'sep' && L.tokens.length > 0 && L.tokens.every(t => t.text === '#');

    // textKey is the key promoteText compares a text line's occurrences by.
    const textKey = L => `${L.indent}|${L.tokens[0].text}`;

    /** varies: L's lead word is an anchor and what follows it differs between its occurrences (promoteText makes it data). */
    function varies(L, bodies) {
        return L.tokens.length >= 2 && isAnchor(L.tokens[0].text) && (bodies.get(textKey(L)) || new Set()).size > 1;
    }

    /** textBodies is, per textKey, the bodies of every text line with it in every sample. */
    function textBodies(all) {
        const bodies = new Map();
        all.forEach(lines => lines.forEach(L => {
            if (L.kind !== 'text') return;
            if (!bodies.has(textKey(L))) bodies.set(textKey(L), new Set());
            bodies.get(textKey(L)).add(L.body);
        }));
        return bodies;
    }

    /**
     * stackRows is the table rows under a stacked header: tableRows, up to
     * the first row that ends the table by its structure: it holds a word
     * ending in ";", it has fewer than half the first row's words, or it
     * starts with a plain word where the first row starts with a value
     * ("Total 400 600"). So a summary line under the table ("online cm 3 ;
     * offline cm 0") stays a line of its own. A row with the same token
     * types as a row already taken is always a row, and the table never
     * ends where the lines left would repeat a shape (the table's, or one
     * among themselves): those lines would be a second table matching the
     * same rows.
     */
    function stackRows(lines, j) {
        const rows = tableRows(lines, j);
        if (rows.length === 0) return rows;
        const first = rows[0];
        const sig = r => r.tokens.map(t => tokType(t.text)).join(',');
        const sigs = new Set([sig(first)]);
        const ends = r => r.tokens.some(t => /;$/.test(t.text)) ||
            r.tokens.length * 2 < first.tokens.length ||
            (/\d/.test(first.tokens[0].text) && /^[A-Za-z][A-Za-z_-]*:?$/.test(r.tokens[0].text));
        let k = 1;
        for (; k < rows.length; k++) {
            const r = rows[k];
            if (sigs.has(sig(r))) continue;
            if (ends(r)) {
                const rest = rows.slice(k).map(sig);
                if (!rest.some((x, n) => sigs.has(x) || rest.indexOf(x) !== n)) break;
            }
            sigs.add(sig(r));
        }
        return rows.slice(0, k);
    }

    /**
     * stackLineFits: a header line above the bottom one sits over the rows'
     * columns. It is indented no less than the rows; at most one of its
     * words overlaps two or more columns (a word wider than its column),
     * and two or more overlap exactly one. A single word fits when it
     * overlaps one column and is indented further than the rows (a title at
     * the rows' indent is a banner).
     */
    function stackLineFits(h, cols, rowIndent) {
        if (h.indent.length < rowIndent) return false;
        const hits = h.tokens.map(t => cols.filter(c => overlap(t, c) > 0).length);
        const placed = hits.filter(n => n === 1).length;
        if (h.tokens.length === 1) return placed === 1 && h.indent.length > rowIndent;
        return placed >= 2 && hits.filter(n => n > 1).length <= 1;
    }

    // Header cells: words separated by one space belong together.
    function headerCells(line) {
        const cells = [];
        const re = /\S+(?: \S+)*/g;
        let m;
        while ((m = re.exec(line.raw))) {
            cells.push({ text: m[0], start: m.index, end: m.index + m[0].length, words: tokensOf(line.raw).filter(t => t.start >= m.index && t.end <= m.index + m[0].length) });
        }
        return cells;
    }

    /** nearest is the column of among nearest to span, as {c, d}. */
    function nearest(span, among) {
        return among.reduce((best, c) => {
            const d = gap(span, c);
            return !best || d < best.d ? { c, d } : best;
        }, null);
    }

    /**
     * stackColumns names a table's columns from a stacked header (see
     * tableColumns) and merges a column with no words into its left
     * neighbour where a row's cell spans both. Returns the columns, each
     * with its words in header line order.
     */
    function stackColumns(headers, rows, spans, byPosition) {
        const cols = spans.map(c => Object.assign({ words: [] }, c));
        const take = (c, text, line) => c.words.push({ text, line });
        // Words over columns first; then the words over none.
        const orphans = [];
        headers.forEach((h, line) => headerCells(h).forEach(cell => {
            const over = cols.filter(c => overlap(cell, c) > 0);
            if (over.length === 1) take(over[0], cell.words.map(w => w.text).join(' '), line);
            else if (over.length === 0) {
                if (!bareMark(cell.text)) orphans.push({ span: cell, text: cell.words.map(w => w.text).join(' '), line });
            }
            else {
                let prev = null;
                cell.words.forEach(w => {
                    // (A bare "#" after a word is that word's: "Port # Vlan"
                    // is "port_nr" and "vlan", whatever is under the "#",
                    // #804 review.)
                    if (bareMark(w.text) && prev) return take(prev, w.text, line);
                    const o = over.filter(c => overlap(w, c) > 0);
                    if (o.length) take((prev = o.reduce((a, b) => (overlap(w, b) > overlap(w, a) ? b : a))), w.text, line);
                    else if (!bareMark(w.text)) orphans.push({ span: w, text: w.text, line });
                });
            }
        }));
        // A column is free for a header line's orphan words when no word of
        // that line is over it (before any orphan is placed: the orphans of
        // several lines can name one column, "WTR" over "(sec)").
        const used = headers.map((h, line) => new Set(cols.filter(c => c.words.some(w => w.line === line))));
        orphans.forEach(o => {
            const left = cols.filter(c => c.end <= o.span.start).pop();
            const right = cols.find(c => c.start >= o.span.end);
            const free = [left, right].filter(c => c && !used[o.line].has(c));
            const near = free.length ? nearest(o.span, free) : null;
            const close = nearest(o.span, cols);
            const c = near ? near.c : close && close.d <= 1 ? close.c : null;
            if (c) take(c, o.text, o.line);
        });
        cols.forEach(c => c.words.sort((a, b) => a.line - b.line));
        if (byPosition) return cols.map(c => Object.assign(c, { words: c.words.map(w => w.text) }));
        // A column still with no words joins its left neighbour only when a
        // row's cell runs across them with a single space.
        const merged = [];
        cols.forEach(c => {
            const prev = merged[merged.length - 1];
            const oneSpace = prev && rows.some(r => {
                const inPrev = r.tokens.filter(t => t.start >= prev.start && t.start < prev.end);
                const inC = r.tokens.filter(t => t.start >= c.start && t.start < c.end);
                return inPrev.length && inC.length && inC[0].start - inPrev[inPrev.length - 1].end === 1;
            });
            if (c.words.length === 0 && oneSpace) prev.end = c.end;
            else merged.push(c);
        });
        return merged.map(c => Object.assign(c, { words: c.words.map(w => w.text) }));
    }

    /**
     * tableColumns splits a table's rows into columns where every row has a
     * space, names them from the header, and returns the columns and each
     * row's cells ({name: [word]}), and the columns whose cells overflowed
     * (wide, sliceTable's only).
     *
     * header is one header line, or a stacked header's lines top to bottom
     * (#508). A column's name is the words over it on every header line, top
     * to bottom ("RxPwr" over "(dBmv)" is rxpwr_dbmv).
     *
     * One header line over rows of different word counts, or with a rule
     * line under it: sliceTable (#513). Otherwise a column with no header
     * word over it is part of the column to its left (a cell value with
     * spaces).
     *
     * Stacked header (stackColumns): a word that overlaps several columns
     * belongs to the one it overlaps most. A word over no column belongs to
     * the nearer of the columns either side of it that no word of its own
     * line is over, at any distance ("WTR" right of its values); else to
     * the nearest column when it is at most one space away; else to none (a
     * header column with no data under it gives no variable). A column
     * still with no words is part of the column to its left only when some
     * row has a single space between them; else it is a column of its own,
     * col<i>.
     */
    /**
     * expandInnerTabs sets the tabs after a line's first word to the
     * 8-column stops the line was laid out at, as the engine's column()
     * reads them (#925): the line reads as the same line laid out with
     * spaces. The indent stays as it is: a template line's indent is
     * matched as written. Tabs are layout only in a sample laid out with
     * spaces as well (laidOut: some line has a gap of two spaces, or a
     * tab and a space in one gap); a sample whose gaps are tabs alone is
     * tab-separated and stays as it is, as do "|" rows, "label: value"
     * lines and lines of two or more "KEY - meaning" entries, where a tab
     * parts entries (gate 1 reads legends as written).
     */
    function expandInnerTabs(raw) {
        if (!/\S[^\S\n]*\t/.test(raw) || /[|]|:[ \t]/.test(raw) || legendPairs(raw).length >= 2) return raw;
        const ind = raw.match(/^[ \t]*/)[0];
        const w = expandTabs(ind).length;
        return ind + expandTabs(' '.repeat(w) + raw.slice(ind.length)).slice(w);
    }
    // laidOut decides for a whole sample, not line by line: one gap of two
    // spaces anywhere (a banner "Router  sw1" over tab-separated lines)
    // makes the sample's tabs layout, so its tabs after a first word are
    // read at their stops. Deciding per line would read a row whose only
    // gap is a tab apart from rows of the same table laid out with spaces
    // (a new false finding in the #925 sweeps); a tab-separated sample
    // with such a banner reads its tabs as stops, which places each value
    // where the engine's column() finds it.
    const laidOut = raws => raws.some(raw => /\S[ \t]*(?: {2}| \t|\t )[ \t]*\S/.test(raw));
    // mixedParagraphs marks the lines of each paragraph (lines to a blank
    // line) whose indents are of one width written two ways ("\t" and
    // eight spaces): such a paragraph reads as written, its tabs after a
    // first word as before #925 too (#963 review). One template line
    // matches one indent as written, so such rows are no one table at
    // any stops; read as before, gate 1 stays loud on them.
    function mixedParagraphs(raws) {
        const out = raws.map(() => false);
        for (let i = 0; i < raws.length;) {
            if (!raws[i].trim()) {
                i++;
                continue;
            }
            let j = i;
            const byWidth = new Map();
            for (; j < raws.length && raws[j].trim(); j++) {
                const ind = raws[j].match(/^[ \t]*/)[0];
                if (!ind) continue;
                const w = expandTabs(ind).length;
                if (!byWidth.has(w)) byWidth.set(w, new Set());
                byWidth.get(w).add(ind);
            }
            if ([...byWidth.values()].some(set => set.size > 1)) for (let k = i; k < j; k++) out[k] = true;
            i = j;
        }
        return out;
    }
    /** expandTabs sets a line's tabs to the next 8-column stop, as a terminal shows them. */
    function expandTabs(raw) {
        let out = '';
        for (const ch of raw) out += ch === '\t' ? ' '.repeat(8 - (out.length % 8)) : ch;
        return out;
    }

    /**
     * namesOver is the words of header cell h that name a column (#796):
     * all of them, but in a cell of joined names one space apart
     * ("POE-VOLTAGE POE-PRIORITY POWER-CYCLE-INTERVAL"), a name in drop
     * (emptyNames: no data under it in any instance of its header) is a
     * header column of its own with no data, which gives no variable (no
     * "poe_voltage_poe_priority"). A cell of plain words is one name,
     * data under all of it or not: "Native Vlan" over right-aligned
     * numbers is never "vlan".
     */
    const JOINED_NAME = /^[A-Za-z][A-Za-z0-9]*(?:[-_][A-Za-z0-9]+)+$/;
    function namesOver(h, line, drop) {
        if (!drop || !drop.size || h.words.length < 2 || !h.words.every(w => JOINED_NAME.test(w.text))) return h.words;
        const all = tokensOf(line.raw);
        const kept = h.words.filter(w => !drop.has(all.findIndex(x => x.start === w.start)));
        return kept.length ? kept : h.words;
    }

    /**
     * emptyNames: for each instance of a table, the joined names of its
     * one-line header (by word index) that namesOver may leave out: no row
     * has data under it in this instance nor in any other with the same
     * header words (#796 review). Instances that disagree ("RX-PKTS
     * TX-PKTS" over RX values in one sample, TX values in another) leave
     * the names joined: one instance's choice would read the other's
     * values under the wrong name. Returns a Map instance -> Set.
     */
    function emptyNames(instances) {
        const out = new Map();
        const byText = new Map();
        instances.forEach(it => {
            const H = Array.isArray(it.headers) ? (it.headers.length === 1 ? it.headers[0] : null) : it.header;
            if (!H || [H, ...it.rows].some(L => /\t/.test(L.raw))) return;
            const words = tokensOf(H.raw);
            const empty = new Set();
            headerCells(H).forEach(h => {
                if (h.words.length < 2 || !h.words.every(w => JOINED_NAME.test(w.text))) return;
                h.words.forEach(w => {
                    if (!it.rows.some(r => r.tokens.some(t => overlap(w, t) > 0))) empty.add(words.findIndex(x => x.start === w.start));
                });
            });
            const k = words.map(x => x.text).join(' ');
            if (!byText.has(k)) byText.set(k, []);
            byText.get(k).push([it, empty]);
        });
        byText.forEach(list => {
            const shared = new Set([...list[0][1]].filter(i => list.every(([, e]) => e.has(i))));
            list.forEach(([it]) => out.set(it, shared));
        });
        return out;
    }

    /**
     * tabIndented: a table whose rows are indented with a tab under a
     * header indented with spaces or none (#925), so its columns count the tab
     * indent by its width (tableColumns). True only when:
     * - every instance has a header; every row is indented with one tab
     *   indent, every header and rule line with one indent of spaces or
     *   none;
     * - every line of every sample (not only the lines under the header:
     *   a "Page 2" line or a second table's header between does not hide
     *   the rows past it, #963 review r963e), blank lines and lines of
     *   only "-", "=", "_" and "+" aside, is one of:
     *   - a copy of the header's bottom line (its words), indented as the
     *     header;
     *   - a line indented neither as the rows nor as wide as them
     *     ("\t" and eight spaces are as wide);
     *   - a row of the table, or a line of one word indented as the rows
     *     (a value record of its own).
     * Else the indents are read as written, as before. The engine
     * matches an indent as written, so only then does one template line
     * read every row, and no line the columns were not checked against
     * has the rows' indent. Read from the lines as written.
     */
    function tabIndented(instances) {
        if (!tabReading || !tabReading.on) return false;
        const indentOf = L => L.raw.match(/^[ \t]*/)[0];
        const words = L => L.raw.trim().split(/\s+/).join(' ');
        const rowInd = new Set();
        const headInd = new Set();
        const rows = new Set();
        const tops = [];
        for (const it of instances) {
            const heads = [].concat(it.headers || it.header || []);
            if (!heads.length || !it.rows.length) return false;
            tops.push(heads[heads.length - 1]);
            it.rows.forEach(r => {
                rowInd.add(indentOf(r));
                rows.add(r);
            });
            heads.concat(it.rule || []).forEach(h => headInd.add(indentOf(h)));
        }
        if (rowInd.size !== 1 || headInd.size !== 1) return false;
        const ind = [...rowInd][0];
        const head = [...headInd][0];
        if (!/\t/.test(ind) || /\t/.test(head)) return false;
        const w = expandTabs(ind).length;
        const all = sampleSets.get(sampleLines.get(tops[0]));
        if (!all) return false;
        const keys = new Set(tops.map(words));
        // Every line of every sample, not only those under the header: a
        // line the walk from a header would not reach ("Page 2" between,
        // a second table's header) could still be read by the rows'
        // template line (#963 review r963e).
        for (const lines of all) {
            for (const L of lines) {
                if (L.kind === 'blank') continue;
                const own = indentOf(L);
                if (keys.has(words(L))) {
                    if (own !== head) return false;
                    continue;
                }
                if (/^[\s=_+-]+$/.test(L.raw)) continue;
                if (own && own !== ind && expandTabs(own).length === w) return false;
                if (own === ind && !rows.has(L) && words(L).split(' ').length > 1) return false;
            }
        }
        return tops.every(top => {
            const lines = sampleLines.get(top);
            return !!lines && lines[top.index] === top;
        });
    }

    function tableColumns(header, rows, rule, drop, tabbed) {
        // A tab inside a row ("interface1\t connected") lines its next
        // word up with the column as a terminal shows it: the columns are
        // read at 8-column tab stops (#513). A tab indent counts too when
        // the table is tabIndented, rows indented with a tab under a
        // header indented with spaces or none, read at the columns they
        // show at (#925). The cells keep their lines.
        const lineList = [].concat(header || [], rows, rule || []);
        if (lineList.some(L => L.innerTab || /\S[^\S\n]*\t/.test(L.raw)) || (tabbed && lineList.some(L => /\t/.test(L.raw)))) {
            const back = new Map();
            const view = L => {
                const raw = expandTabs(L.raw);
                const v = Object.assign({}, L, { raw, indent: raw.match(/^\s*/)[0], tokens: tokensOf(raw) }, L.innerTab ? { innerTab: false } : {});
                back.set(v, L);
                return v;
            };
            const res = tableColumns(Array.isArray(header) ? header.map(view) : header && view(header), rows.map(view), rule && view(rule), drop);
            res.rows.forEach(x => {
                x.line = back.get(x.line);
            });
            return res;
        }
        // A one-line header over rows of different word counts (values with
        // spaces, empty cells), or with a rule line under it: the columns
        // are the header's (#513), when two or more of its words are words
        // and it has two or more cells or a rule line, and no row has one
        // of its words where it is (a legend line "e - extended", a sentence,
        // or a row read as a header, " ip-info interface    wan-br" over
        // " ip-info mtu   9216", is no header to slice by). Other rows of
        // one word count keep their word positions.
        const one = !header ? null : Array.isArray(header) ? (header.length === 1 ? header[0] : null) : header;
        // (A rule line of one dash run under a one-cell title is no
        // column layout.)
        // (A header a rule line of runs made one, ruledHeader, #1009, has
        // its words by their places, a digit in them or not: "Uptime7
        // State  Count4" over "--------  -----…".)
        const sliceable = one && (one.ruledHeader && rule ? one.tokens.length : one.tokens.filter(t => isAnchor(t.text)).length) >= 2 && ((rule && rule.tokens.length >= 2) || headerCells(one).length >= 2) &&
            !rows.some(r => r.tokens.some(t => one.tokens.some(h => h.text === t.text && overlap(h, t) > 0)));
        // Rows of one word count, more than the header has cells, whose
        // runs of single-spaced words are no more than its cells, hold
        // values with spaces too ("Slow periodic" under "Transmit State",
        // #515), when those runs are words with no digit ("1
        // 209.165.200.225" under "IKE Peer" is two values).
        const spaced = () => {
            const n = headerCells(one).length;
            const runs = rows.map(chunksOf);
            const multi = runs.flat().filter(c => c.length > 1);
            return rows[0].tokens.length > n && runs.every(c => c.length <= n) && multi.length > 0 && multi.every(c => c.every(t => !/\d/.test(t.text)));
        };
        // (Rows of one word count but other chunk counts, "spare 20" where
        // the others have a word and a Vlan apart, are read by position
        // too, #513.)
        // So are rows of one shape with fewer chunks than the header has
        // cells ("spare 20" with nothing under Vlan, in every row), or a
        // chunk under another header cell than its place ("spare  unit"
        // under Name, with Status empty).
        const chunks0 = chunksOf(rows[0]).length;
        const offPlace = () => {
            const hc = headerCells(one);
            return rows.some(r => {
                const ch = chunksOf(r);
                if (ch.length < hc.length) return true;
                if (ch.length !== hc.length) return false;
                return ch.some((c, k) => {
                    const span = { start: c[0].start, end: c[c.length - 1].end };
                    let best = hc.reduce((b, h, j) => (overlap(span, h) > (b < 0 ? 0 : overlap(span, hc[b])) ? j : b), -1);
                    // (Over no header cell: the nearest.)
                    if (best < 0) best = hc.indexOf(nearest(span, hc).c);
                    return best !== k;
                });
            });
        };
        if (sliceable && (rule || rows.some(r => r.tokens.length !== rows[0].tokens.length || chunksOf(r).length !== chunks0) || offPlace())) return sliceTable(one, rows, rule);
        if (sliceable && spaced()) return Object.assign(sliceTable(one, rows, rule), { spaced: true });
        const spans = rowColumns(rows);
        const byPosition = spans.byPosition;
        let cols = spans.cols;
        const headers = !header ? [] : Array.isArray(header) ? header : [header];
        if (headers.length > 1) {
            cols = stackColumns(headers, rows, cols, byPosition);
        } else if (headers.length) {
            const cells = headerCells(headers[0]);
            const merged = [];
            cols.forEach(c => {
                if (!byPosition && merged.length && !cells.some(h => overlap(h, c) > 0)) {
                    merged[merged.length - 1].end = c.end;
                } else {
                    merged.push(Object.assign({ words: [] }, c));
                }
            });
            cols = merged;
            cells.forEach(h => {
                const over = cols.filter(c => overlap(h, c) > 0);
                const c = over.length <= 1 ? over[0] || nearest(h, cols).c : null;
                const names = namesOver(h, headers[0], drop);
                if (c) c.words.push(...names.map(w => w.text));
                else {
                    let prev = null;
                    names.forEach(w => {
                        // (A bare "#" after a word is that word's: "Port #
                        // Vlan" is "port_nr" and "vlan", whatever is under
                        // the "#"; one before any word, over no data, names
                        // nothing, #804 review.)
                        if (bareMark(w.text) && prev) return prev.words.push(w.text);
                        const on = cols.find(col => overlap(w, col) > 0);
                        if (!on && bareMark(w.text)) return;
                        // (A unit over no data is the word's before it, as
                        // "Age (min)" is one cell, #818: "Down Mbps Vlan"
                        // over two values is "down_mbps" and "vlan", never
                        // "down" and "mbps_vlan".)
                        prev = on || (prev && unitWord(w.text) ? prev : nearest(w, over).c);
                        prev.words.push(w.text);
                    });
                }
            });
        }
        const names = columnNames(cols.map((c, i) => (c.words && cellName(c.words)) || `col${i + 1}`), cols.map(c => spellOf(c.words)));
        cols.forEach((c, i) => {
            c.name = names[i];
        });
        // Rows of one word per column take them in order: a short value's
        // next word can start under a longer value of another row.
        const byIndex = byPosition || rows.every(r => r.tokens.length === cols.length);
        const cellRows = rows.map(r => {
            const cells = {};
            r.tokens.forEach((t, k) => {
                const c = byIndex ? cols[k] : cols.find(col => t.start >= col.start && t.start < col.end) || cols[cols.length - 1];
                (cells[c.name] = cells[c.name] || []).push(t.text);
            });
            return { line: r, cells };
        });
        return { names: cols.map(c => c.name), rows: cellRows, heads: headers.length === 1 ? cols.map(c => (c.words || []).join(' ')) : null };
    }

    /**
     * headerSpans is a one-line header's columns (#513).
     *
     * - A rule line under the header ("---  ------  ----") of two or more
     *   dash runs gives the columns: one per run, named from the header
     *   words over it (a word over no run names the nearest).
     * - Otherwise the columns are the header's cells (words one space
     *   apart), each split before a word where the rows split it: fewer
     *   rows have a word running across the space before it than have a
     *   word starting under it (a value overflowing its column crosses it
     *   in some rows), and it doesn't start with a bracket (a unit: "Age
     *   (min)"). "Speed Type" over "auto 10/100BaseTX" is two columns;
     *   "MAC Address" over "0211.2233.4401" is one. split lists
     *   more places to split (header word indexes, sliceTable's).
     * - A column of the rows' (a run of positions every row has a space
     *   either side of) that no header word is over or next to, its words
     *   two or more spaces from their neighbours, is a column of its own,
     *   with no name. Such columns one space apart ("* >" over "* #") are
     *   tried as one. Words wholly left of the first column (status
     *   codes before "Network"), in half the rows or more, are a column of
     *   their own too.
     *
     * Returns [{start, end, words}] left to right.
     */
    /**
     * A column edge inside a run of a rule line, by positions (#1009): the
     * rows with two chunks (words two or more spaces apart) wholly inside
     * the run, two or more of them, whose first chunks end in other places
     * while their second chunks start in one place, or end in one place (a
     * right-aligned value): "44662  full duplex" and "674    admin down"
     * under one run. Padding inside a value ends its first chunk in one
     * place ("Oct  6 17:00:07", "Mar  4 13:49:00") or moves both ends of
     * the second ("standby  42", "up  12"). edgeAt is where the second
     * chunks start, when that is one place, else -1.
     */
    function edgeAt(rows, run) {
        const pairs = edgePairs(rows, run);
        return edgeIn(rows, run) && new Set(pairs.map(p => p.start)).size === 1 ? pairs[0].start : -1;
    }
    function edgePairs(rows, run) {
        return rows.map(r => {
            const ts = r.tokens.filter(t => t.start >= run.start && t.end <= run.end);
            const at = ts.findIndex((t, k) => k > 0 && t.start - ts[k - 1].end >= 2);
            if (at < 0) return null;
            let e = at;
            while (e + 1 < ts.length && ts[e + 1].start - ts[e].end === 1) e++;
            return { end: ts[at - 1].end, start: ts[at].start, last: ts[e].end };
        }).filter(Boolean);
    }
    function edgeIn(rows, run) {
        const pairs = edgePairs(rows, run);
        const one = k => new Set(pairs.map(p => p[k])).size === 1;
        return pairs.length >= 2 && !one('end') && (one('start') || one('last'));
    }
    /**
     * A column edge one space wide under two header words one space apart
     * over one run (#1009 review): every row with words in the run has a
     * word ending where the first header word ends and the next word
     * starting where the second starts, and those first words start in
     * two or more places (right-aligned): "Index Role" over
     * "  198.51.100.11 Wed Oct 22 …" and " 198.51.100.193 Mon Oct  3 …".
     * Padding inside one value starts its words in one place.
     */
    function edgeOne(rows, run, ws) {
        const inRun = rows.filter(r => r.tokens.some(t => overlap(t, run) > 0));
        return inRun.length >= 2 && ws.some((w, k) => k > 0 && w.start - ws[k - 1].end === 1 && inRun.every(r => r.tokens.some(t => t.end === ws[k - 1].end && t.start >= run.start) && r.tokens.some(t => t.start === w.start)) &&
            new Set(inRun.map(r => r.tokens.find(t => t.end === ws[k - 1].end).start)).size >= 2);
    }
    /**
     * eqPaired tells whether the runs of an "=" rule pair with the header's
     * words and the rows agree (#692 review r1008a). By positions alone:
     * - each header word lies inside exactly one run, and each run is
     *   over at least one word;
     * - the words under one run are one space apart ("Time Stamp"), and
     *   no row has a gap of two spaces or more, between two values
     *   under that run, over the space between two of them ("eth96
     *   eth52" under "Last Change Tx Bytes" is two columns; a count
     *   right-aligned under "Rx Pkts" is one value);
     * - two words one space apart under two runs ("Index Unit" over
     *   "===== ====") are two columns only where every row has a value
     *   under each run, none over the gap between the runs and none one
     *   space after a value under the first ("full duplex" under "Port
     *   List" over "==== ======" is one value);
     * - every row value lies under a run, and one built across padding
     *   or of more than one word starts inside one (r1008c, r1008d and
     *   r1008e, header and rule right of the rows); a one-word value
     *   not so built need only overlap its run (r1008f, a count
     *   right-aligned under "Count");
     * - no row value lies under two runs, and none, two spaces or more
     *   after the value before it, starts past the last run and the
     *   last word, runs past the last run's end after a value under it,
     *   or lies under the same run as the value before it, where no row
     *   runs one value of words across that gap, a space between two of
     *   its words inside it.
     */
    function eqPaired(words, runs, rows) {
        const inside = (w, t) => w.start >= t.start && w.end <= t.end;
        const of = words.map(w => runs.findIndex(t => inside(w, t)));
        if (of.some(k => k < 0)) return false;
        if (runs.some((t, k) => !of.includes(k))) return false;
        const toks = rows.map(r => tokensOf(r.raw));
        if (toks.some(ts => ts.some(x => runs.filter(t => overlap(x, t) > 0).length > 1))) return false;
        // (Nor where a row has a value two spaces or more after the value
        // before it that starts past the last run and the last word, runs
        // past the last run's end after a value under it, or lies under
        // the same run as the value before it: read as a "-" rule's
        // columns, that run's column would take both, as in "498849048
        // 755", "full duplex   508", "82  admin down" and "no link  21",
        // where the header's cells read a column of their own. #692 round
        // 5, fuzz cases s1001-465, s1002-52, s1006-683 and s1018-972.)
        const last = runs[runs.length - 1], past = Math.max(last.end, words[words.length - 1].end);
        const valueEnd = (ts, m) => {
            while (m + 1 < ts.length && ts[m + 1].start - ts[m].end === 1) m++;
            return ts[m].end;
        };
        const values = toks.map(ts => ts.reduce((vs, x, m) => {
            if (m > 0 && x.start - ts[m - 1].end === 1) {
                const v = vs[vs.length - 1];
                v.end = x.end;
                v.spaces.push(x.start - 1);
            } else vs.push({ start: x.start, end: x.end, spaces: [] });
            return vs;
        }, []));
        // (A gap another row runs one value of words across, one space
        // between its words inside the gap, is padding inside one value:
        // "Tue Jun  7 14:42:19 2016" under "Time Stamp" beside "Wed May
        // 25 13:43:18 2016". One word across it is not: "198.51.100.154/25"
        // over the gap of "192.0.2.90/28  full duplex".)
        const crossed = (a, b) => values.some(vs => vs.some(v => v.start < a && v.end > b && v.spaces.some(c => c >= a && c < b)));
        // (Nor where a row value, padding inside it as above taken in,
        // lies under no run: the rule's runs then don't mark the rows'
        // columns, as where the header and rule sit right of the rows.
        // #692 round 6, review r1008c, p/b.txt and fuzz case s1105-241.
        // A value built across padding, or whose first piece has more
        // than one word, must start inside a run as well: "Jun" under no
        // run took in "1 04:35" beside "Sep 10 07:34" and so reached the
        // run the header moved over, review r1008d, p/m3.txt and fuzz
        // case s115-467; "18 days" starts two columns before the "Owner"
        // run, overlapping it, and "a b c d e" one before "Hop", where the
        // "=" reading cuts at the run's start, review r1008e, p/m1.txt and
        // fuzz cases s5012-31 and s5028-206. "Sat Jun  7 14:42" under "Up
        // Since" starts inside its run and runs past it.)
        const under = v => runs.some(t => overlap(v, t) > 0);
        const starts = v => runs.some(t => v.start >= t.start && v.start < t.end);
        const whole = vs => vs.reduce((ws, v) => {
            const p = ws[ws.length - 1];
            if (p && crossed(p.end, v.start)) p.end = v.end;
            else ws.push({ start: v.start, end: v.end, first: v });
            return ws;
        }, []);
        if (values.some(vs => whole(vs).some(v => !under(v) || ((v.end > v.first.end || v.first.spaces.length > 0) ? !starts(v.first) : !under(v.first))))) return false;
        if (toks.some(ts => ts.some((x, m) => m > 0 && x.start - ts[m - 1].end >= 2 && (x.start >= past || (valueEnd(ts, m) > last.end && overlap(ts[m - 1], last) > 0) || runs.some(t => overlap(ts[m - 1], t) > 0 && overlap(x, t) > 0)) && !crossed(ts[m - 1].end, x.start)))) return false;
        for (let k = 1; k < words.length; k++) {
            const gap = words[k].start - words[k - 1].end;
            if (of[k] === of[k - 1]) {
                if (gap !== 1) return false;
                const c = words[k - 1].end, t = runs[of[k]];
                const wide = toks.some(ts => ts.some((x, m) => m > 0 && overlap(ts[m - 1], t) > 0 && overlap(x, t) > 0 && ts[m - 1].end <= c && x.start > c && x.start - ts[m - 1].end >= 2));
                if (wide) return false;
                // (Nor where fewer rows run a value across the space
                // between the words than start one under the second: the
                // header's own cut may be right, so the "=" rule keeps it,
                // as generate-core/66 does ("Role Owner" over "813563102
                // access", "Name Peer" over "596024227 Gi0/15", "Vlan" over
                // "8701"). "Slot Port" over "Gi0/ up 3 days" and "IKE Peer"
                // over "Sun Nov 24 18:48:35 2025" share their positions, so
                // the dates under "IKE Peer" are cut too, silent as on /66: positions
                // can't tell one column of several words from two columns,
                // #973. #692 reviews r1015a and r1008b.)
                const w = words[k], p = words[k - 1];
                const crossed = toks.filter(ts => ts.some(x => x.start < w.start && x.end > p.end)).length;
                const under = toks.filter(ts => ts.some(x => x.start >= w.start && x.start < w.end)).length;
                if (crossed < under) return false;
            } else if (gap === 1) {
                const a = runs[of[k - 1]], b = runs[of[k]];
                const hole = { start: a.end, end: b.start };
                const two = toks.every(ts => {
                    if (ts.some(x => overlap(x, hole) > 0)) return false;
                    const xa = ts.filter(x => overlap(x, a) > 0), xb = ts.filter(x => overlap(x, b) > 0);
                    return xa.length > 0 && xb.length > 0 && xb[0].start - xa[xa.length - 1].end >= 2;
                });
                if (!two) return false;
            }
        }
        return true;
    }

    /**
     * poolEqRules makes the tables under one header over "=" rules (the
     * header's words at the same places in any sample, whatever its
     * indent and whatever the rule) take the "=" reading together or not
     * at all. Each table's rule is judged, by eqPaired, over all those
     * tables' rows, shifted by the difference of indents; where every
     * table's rule pairs, each rule's rows (eqRows) are all of them and it
     * stays closed (eqClosed) only where every one is; where any refuses,
     * none is closed and each table reads as generate-core/66 does.
     * Judged one table at a time, a table of short rows that end before
     * the header's last word could take the "=" reading where a table of
     * full rows under the same header refused it; read in one group, the
     * short rows' line then read a full row, its later values run into
     * one field, gate 1 passing (#692 round 4, fuzz case s911-140); or a
     * second table of one short row read the header's cells while the
     * first took the "=" reading, a date cut in two (round 5, fuzz case
     * s1013-806). One header over two rules of other run lengths
     * (s1101-567) or at two indents (s1111-172) is one group too (round 6,
     * review r1008c). A header indented with tabs groups only with the
     * same line.
     */
    function poolEqRules(perSample) {
        const byKey = new Map();
        const walk = items => items.forEach(it => {
            if (it.kind === 'section') walk(it.body);
            if (it.kind !== 'table' || !it.rule || !/^[ \t]*=+(?:[ \t]+=+)+[ \t]*$/.test(it.rule.raw)) return;
            const lead = /^[ \t]*/.exec(it.header.raw)[0];
            const tabbed = lead.includes('\t');
            const key = tabbed ? '\0' + it.header.raw : it.header.raw.slice(lead.length);
            if (!byKey.has(key)) byKey.set(key, []);
            byKey.get(key).push({ it, indent: tabbed ? 0 : lead.length });
        });
        perSample.forEach(walk);
        byKey.forEach(tables => {
            const rules = [...new Set(tables.map(t => t.it.rule))];
            if (rules.length < 2) return;
            const own = tables.map(t => [...new Set(t.it.rule.eqRows || t.it.rows)]);
            // Every row of the group in table i's frame, or null where a
            // row can't be moved there (too few leading spaces).
            const frame = i => {
                const out = new Set(own[i]);
                for (let j = 0; j < tables.length; j++) {
                    if (j === i) continue;
                    const d = tables[i].indent - tables[j].indent;
                    for (const r of own[j]) {
                        if (out.has(r)) continue;
                        if (d === 0) out.add(r);
                        else if (d > 0) out.add({ raw: ' '.repeat(d) + r.raw });
                        else if (/^ */.exec(r.raw)[0].length >= -d) out.add({ raw: r.raw.slice(-d) });
                        else return null;
                    }
                }
                return [...out];
            };
            const unions = tables.map((t, i) => frame(i));
            const pairs = tables.every((t, i) => {
                const ruleToks = tokensOf(t.it.rule.raw);
                return unions[i] && t.it.rule.eqClosed === true && ruleToks.length >= 2 && ruleToks.every(x => /^=+$/.test(x.text)) &&
                    eqPaired(tokensOf(t.it.header.raw), ruleToks, unions[i]);
            });
            tables.forEach((t, i) => {
                if (pairs) t.it.rule.eqRows = unions[i];
                t.it.rule.eqClosed = pairs;
            });
        });
    }

    function headerSpans(H, rows, rule, split) {
        const words = tokensOf(H.raw);
        // (A run of "~", xr's rule, marks a column as one of "-" does:
        // "~~~~~~~~~~" under "Time Stamp" is one column, #692. So does a
        // run of "=", when every run of the rule is one: "==========" under
        // "Time Stamp" too. A rule that mixes "=" runs with "-" runs is no
        // column rule, as in ruleDoubts (#1002), #692. Nor is one over
        // rows that end before their block does, eqClosed: a row pushed
        // out of the table, #692. Nor is one whose runs don't pair with
        // the header's words, or whose rows disagree with the pairing
        // (eqPaired), #692 review r1008a.)
        const ruleToks = rule ? tokensOf(rule.raw) : [];
        const eqRule = rule && rule.eqClosed === true && ruleToks.length >= 2 && ruleToks.every(t => /^=+$/.test(t.text)) && eqPaired(words, ruleToks, rule.eqRows ? [...new Set(rows.concat(rule.eqRows))] : rows);
        const runs = ruleToks.filter(t => /^(?:-+|~+)$/.test(t.text) || (eqRule && /^=+$/.test(t.text)));
        if (runs.length >= 2 && runs.length === rule.tokens.length) {
            // Each run is a column of its own, two runs one space apart
            // under two header words one space apart included: "Port Vlan"
            // over "---- ----" over "Gi0/1  10" is two columns, a value
            // one place past its run. Layout can't tell that from one
            // header cell over two runs, "Tx Bytes" over "-- ------------"
            // over "Oct  9 20:45:31", so that one stays two columns too and
            // its rows' chunks across the space leave gate 1 failing
            // (#1009 review r1015b).
            const spans = runs.map(t => ({ start: t.start, end: t.end }));
            const out = spans.map(t => ({ start: t.start, end: t.end, words: [] }));
            const wordsOf = new Map(out.map(c => [c, []]));
            words.forEach(w => {
                const over = out.filter(c => overlap(w, c) > 0);
                const c = over.length ? over.reduce((x, y) => (overlap(w, y) > overlap(w, x) ? y : x)) : nearest(w, out).c;
                c.words.push(w.text);
                wordsOf.get(c).push(w);
            });
            // A run under two or more header words is split before a word
            // that every row with a word in the run has a word starting
            // under, two spaces or more after a word of the run's part
            // before it, and where the part before ends in other places in
            // other rows: evidence of two columns, a value of its own of
            // varying width ("Admin Oper" over "~~~~~~~~~~", "up    down"
            // and "down  up"). A value with padding inside it stays one:
            // "Last Change" over "Jan  5 10:00:01" ("Jan" and "Feb" end in
            // one place), "Time Stamp" over "Tue Jun  7", "DSE Location"
            // over "[0 ,0 ,0 ]" and "Peer Tunnel Add" over a right-aligned
            // address (#753 review).
            const split = [];
            out.forEach(c => {
                const ws = wordsOf.get(c);
                let cur = { start: c.start, end: c.end, words: [ws.length ? ws[0].text : null].filter(Boolean) };
                ws.forEach((w, k) => {
                    if (k === 0) return;
                    const inRun = rows.filter(r => r.tokens.some(t => t.end > cur.start && t.start < c.end));
                    const lastEnd = r => r.tokens.filter(t => t.start >= cur.start && t.end < w.start - 1).reduce((m, t) => Math.max(m, t.end), -1);
                    // (So is one the rows show a column edge in, edgeAt,
                    // where the word starts, every row with a word there,
                    // one space after a word before it or more: "Speed
                    // Name" over "44662  full duplex" and "854198 no
                    // link", #1009 review.)
                    const cut = inRun.length > 1 && inRun.every(r => r.tokens.some(t => t.start === w.start) && lastEnd(r) >= 0 && !r.tokens.some(t => t.start < w.start && t.end > w.start - 2)) &&
                        new Set(inRun.map(lastEnd)).size > 1 ||
                        (inRun.length > 1 && edgeAt(rows, c) === w.start && inRun.every(r => r.tokens.some(t => t.start === w.start) && !r.tokens.some(t => t.start < w.start && t.end >= w.start)));
                    if (cut) {
                        cur.end = w.start - 1;
                        split.push(cur);
                        cur = { start: w.start, end: c.end, words: [w.text] };
                    } else cur.words.push(w.text);
                });
                // (A run not split is one column whose edges the rule
                // fixes, #816.)
                if (cur.start === c.start) cur.ruled = true;
                // (Its header words one space apart and wholly inside it,
                // one header cell: a run with one cell over it is one
                // value, #1009. oneCell keeps the run's own edges.)
                // (Not where the rows show a column edge inside the run,
                // edgeIn: then it may hold two columns under one header
                // cell, "Speed Name" over "44662  full duplex" and "674
                // admin down".)
                if (cur.ruled && ws.length > 0 && ws.every((w, k) => w.start >= c.start && w.end <= c.end && (k === 0 || w.start - ws[k - 1].end === 1)) && !edgeIn(rows, c) && !edgeOne(rows, c, ws)) cur.oneCell = { start: c.start, end: c.end };
                split.push(cur);
            });
            return split;
        }
        const out = [];
        // (A rule line of runs only, of any run character, the "=" ones
        // reaching here: two words of one header cell wholly inside one
        // run, and no other header word in it, with every word of the rows that
        // overlaps the run wholly inside it, and the rows' second chunks
        // in the run starting in other places and ending in other places
        // (no column edge under the second word, padding inside a value),
        // are one column the rule marks, not two: "Last Change" over
        // "===========" over "up  12" and "standby  13", #1009. That is
        // all it settles: a row with two chunks in such a run is in doubt
        // (runMerged), wherever its chunks land, so the table is loud,
        // not read. A run under words of two header cells, "Port List  Oper
        // Status" over one run, is no such column: those words' own places
        // read it, as before.)
        const ruleRuns = rule && rule.tokens.length >= 2 && rule.tokens.every(t => /^(?:-+|~+|=+)$/.test(t.text)) ? rule.tokens : [];
        const oneRun = (cell, p, w) => {
            const run = ruleRuns.find(t => p.start >= t.start && w.end <= t.end);
            if (!run || words.some(x => overlap(x, run) > 0 && !cell.words.some(y => y.start === x.start)) || !rows.every(r => r.tokens.every(t => overlap(t, run) === 0 || (t.start >= run.start && t.end <= run.end)))) return null;
            const seconds = rows.map(r => {
                const ts = r.tokens.filter(t => overlap(t, run) > 0);
                const at = ts.findIndex((t, k) => k > 0 && t.start - ts[k - 1].end >= 2);
                if (at < 0) return null;
                let e = at;
                while (e + 1 < ts.length && ts[e + 1].start - ts[e].end === 1) e++;
                return { start: ts[at].start, end: ts[e].end };
            }).filter(Boolean);
            return seconds.length >= 2 && new Set(seconds.map(x => x.start)).size > 1 && new Set(seconds.map(x => x.end)).size > 1 ? run : null;
        };
        headerCells(H).forEach(cell => {
            let cur = null;
            cell.words.forEach((w, k) => {
                // A unit in brackets stays with its word: "Age (min)".
                const merged = cur && k > 0 && !/^[([]/.test(w.text) && oneRun(cell, cell.words[k - 1], w);
                if (merged) cur.runMerged = { start: merged.start, end: merged.end };
                if (cur && k > 0 && !/^[([]/.test(w.text) && !merged) {
                    const p = cell.words[k - 1];
                    const crossed = rows.filter(r => r.tokens.some(t => t.start < w.start && t.end > p.end)).length;
                    const under = rows.filter(r => r.tokens.some(t => t.start >= w.start && t.start < w.end)).length;
                    if (crossed < under || (split && split.has(words.findIndex(x => x.start === w.start)))) {
                        out.push(cur);
                        cur = null;
                    }
                }
                if (!cur) cur = { start: w.start, end: w.end, words: [] };
                cur.end = w.end;
                cur.words.push(w.text);
            });
            if (cur) out.push(cur);
        });
        // Its words must be cells of their own: two or more spaces from the
        // words beside them in every row.
        const inside = (t, c) => t.start >= c.start && t.end <= c.end;
        const apart = c => rows.every(r => r.tokens.every((t, k) => {
            if (!inside(t, c)) return true;
            const a = r.tokens[k - 1];
            const b = r.tokens[k + 1];
            return (!a || inside(a, c) || t.start - a.end >= 2) && (!b || inside(b, c) || b.start - t.end >= 2);
        }));
        // Words wholly left of the first header column (a status code
        // before "Network": " *> 10.0.0.0/8") are a column of
        // their own, not part of the first one, when half the rows or more
        // have them (a rare flag before a glued value is no column).
        const first = out.reduce((a, b) => (b.start < a.start ? b : a), out[0]);
        const lefts = first ? rows.map(r => r.tokens.filter(t => t.end < first.start)) : [];
        const left = lefts.flat();
        if (lefts.filter(ts => ts.length).length * 2 >= rows.length && left.length) out.push({ start: left.reduce((m, t) => Math.min(m, t.start), Infinity), end: left.reduce((m, t) => Math.max(m, t.end), 0), words: [] });
        const heads = out.slice();
        // Row columns one space apart ("* >" over "* #") are tried as one.
        const unheaded = [];
        rowColumns(rows).cols.forEach(c => {
            if (!heads.every(h => gap(h, c) >= 2)) return;
            const prev = unheaded[unheaded.length - 1];
            if (prev && c.start - prev.end < 2) prev.end = c.end;
            else unheaded.push({ start: c.start, end: c.end });
        });
        unheaded.forEach(c => {
            if (apart(c)) out.push({ start: c.start, end: c.end, words: [] });
        });
        return out.sort((a, b) => a.start - b.start);
    }

    /** chunksOf is a row's runs of words one space apart. */
    function chunksOf(r) {
        const chunks = [];
        r.tokens.forEach(t => {
            const c = chunks[chunks.length - 1];
            if (c && t.start - c[c.length - 1].end === 1) c.push(t);
            else chunks.push([t]);
        });
        return chunks;
    }

    /**
     * sliceRow cuts a table row into cells at the columns cols (#513): a
     * cell is the text between the column boundaries, so a value with
     * spaces is one cell and an empty cell is no cell. Returns, per
     * column, its chunks (runs of words one space apart: a cell holds one,
     * unless it overflowed, see below) or null.
     *
     * - A row with as many chunks as there are columns has one chunk per
     *   column, in order, when each chunk sits over its own column (the
     *   one it overlaps most, or the nearest) and no chunk has a word
     *   over another column only (#801). Otherwise it is read as below,
     *   and its reading is in doubt (cells.doubt, #513).
     * - Otherwise each word belongs to the column whose header it overlaps
     *   most; a word under no header word belongs with the chunk's words
     *   before it, or, before the chunk's first word under one, to the
     *   nearest column. A chunk under no header word at all belongs to the
     *   nearest column. A chunk whose
     *   words belong to different columns is split between them (a value
     *   that fills its column, one space before the next: "Half Duplex
     *   2950-S notconnect").
     * - The overflow rule: cells keep their order. A cell that would land
     *   in a column at or left of the previous cell's goes to the column
     *   after that one, or, past the last column, joins the last cell.
     */
    function sliceRow(r, cols, noJoin) {
        const chunks = chunksOf(r);
        const n = cols.length;
        const cells = new Array(n).fill(null);
        // (In order only when each chunk sits over its own column, the one
        // it overlaps most, or, over none, the nearest: "spare  unit" under
        // Name, with Status empty, is no name and status. Otherwise the
        // row is read by position, and its reading is in doubt.)
        const over = ch => {
            const span = { start: ch[0].start, end: ch[ch.length - 1].end };
            let b = -1;
            let bo = 0;
            cols.forEach((c, k) => {
                if (overlap(span, c) > bo) {
                    bo = overlap(span, c);
                    b = k;
                }
            });
            return b >= 0 ? b : cols.indexOf(nearest(span, cols).c);
        };
        // (A chunk with a word over another column only, a column holding
        // its own chunk, is two values in that column, not one cell:
        // "33       8 down" under "RX-PKTS TX-PKTS" read as one column,
        // and "STATE", is no state "8 down", #801.)
        const straddles = (ch, k) => ch.length > 1 && ch.some(t => overlap(t, cols[k]) === 0 && cols.some((c, j) => j !== k && overlap(t, c) > 0));
        if (chunks.length === n) {
            if (chunks.every((c, k) => over(c) === k && !straddles(c, k))) {
                chunks.forEach((c, k) => {
                    cells[k] = [c];
                });
                return cells;
            }
            cells.doubt = true;
            cells.order = chunks;
            // (Where each chunk stands, by itself: doubtOf's kind check.)
            cells.stands = chunks.map(over);
        }
        // A word overlapping two columns as much goes to the later one when
        // the word before it in its chunk holds the earlier one ("cust-a
        // 0x1853b" over "---------  ----------" is two cells, #513).
        const best = (t, prev) => {
            let b = -1;
            let bo = 0;
            cols.forEach((c, k) => {
                const o = overlap(t, c);
                if (o > bo || (o > 0 && o === bo && b === prev)) {
                    bo = o;
                    b = k;
                }
            });
            return b;
        };
        let last = -1;
        const joined = new Set();
        chunks.forEach(ch => {
            let ks = [];
            ch.forEach((t, i) => ks.push(best(t, i > 0 ? ks[i - 1] : -2)));
            const first = ks.find(k => k >= 0);
            if (first === undefined) {
                const span = { start: ch[0].start, end: ch[ch.length - 1].end };
                const near = cols.indexOf(nearest(span, cols).c);
                ks = ks.map(() => near);
            } else {
                // Words before the first one under a header go to their
                // nearest column (a right-aligned "0" just past "Age (sec)",
                // one space before the MAC under "Hardware Addr"); the others
                // go with the words before them.
                let prev = -1;
                ks = ks.map((k, i) => (k >= 0 ? (prev = k) : prev >= 0 ? prev : cols.indexOf(nearest(ch[i], cols).c)));
            }
            let i = 0;
            while (i < ch.length) {
                let j = i + 1;
                while (j < ch.length && ks[j] === ks[i]) j++;
                // A whole chunk wholly inside a ruled run with one header
                // cell over it, after a cell wholly inside it too, is more
                // of that cell's value, set apart by padding ("Thu Oct  6
                // 17:00:07 2016" under one run of "-" under "Up/Down
                // State"), not a value pushed to the next column (#1009).
                const c = last >= 0 ? cols[last].oneCell : null;
                const within = x => x.start >= c.start && x.end <= c.end;
                if (!noJoin && i === 0 && j === ch.length && last >= 0 && ks[i] === last && c && within({ start: ch[0].start, end: ch[ch.length - 1].end }) && cells[last].every(cs => cs.every(within))) {
                    cells[last].push(ch);
                    joined.add(last);
                    i = j;
                    continue;
                }
                const k = ks[i] > last ? ks[i] : last + 1;
                // (A cell moved off the column it stands under is a guess:
                // the row is in doubt, #513. A second chunk under the last
                // cell's own column, which joins that cell, stays where it
                // stands: "0h  0m 10s" under Age.)
                if (k >= n ? ks[i] !== last : k !== ks[i]) cells.doubt = cells.pushed = true;
                if (k >= n) cells[last].push(ch.slice(i, j));
                else {
                    cells[k] = [ch.slice(i, j)];
                    last = k;
                }
                i = j;
            }
        });
        // (Read by position as it would be in order, one chunk per column,
        // with no cell moved: no guess after all.)
        if (cells.order && !cells.pushed && chunks.every((c, k) => cells[k] && cells[k].length === 1 && cells[k][0].length === c.length && c.every((t, x) => cells[k][0][x] === t))) {
            delete cells.doubt;
            delete cells.order;
        }
        // (Nor where a chunk joined its cell under a ruled run, no cell
        // moved, and each word sits wholly inside its column's run, one
        // header cell over each: the rule reads the row, not the count of
        // its chunks, #1009. A row with a chunk joined and a word outside
        // such a run is sliced as it was without the join: the join is a
        // guess there.)
        // (A column with no such run of its own needs only to keep out of
        // the joined columns' runs: "Prefix  State" over one run beside
        // "Time Stamp" over its own.)
        const runsJoined = [...joined].map(k => cols[k].oneCell);
        const ruled = joined.size && cells.every((cs, k) => !cs || (cols[k].oneCell ? cs.every(ch => ch.every(t => t.start >= cols[k].oneCell.start && t.end <= cols[k].oneCell.end)) : !joined.has(k) && cs.every(ch => ch.every(t => runsJoined.every(c => t.end <= c.start || t.start >= c.end)))));
        if (cells.order && !cells.pushed && ruled) {
            delete cells.doubt;
            delete cells.order;
            delete cells.stands;
        }
        // (Nor in a row with its first cell empty: its chunks are placed by
        // where they stand alone, and a join there is one guess on another,
        // "          Jun  9 08:41:29    Feb 22 08:33:23" under "Index  Last
        // Change  Count", #1009. Read so, a row of as many chunks as
        // columns stays in doubt: its chunks in order would put the first
        // under the empty first column, "Nov 13 05:26:03" as the Type.)
        if (joined.size && ruled && !cells[0]) {
            const alone = sliceRow(r, cols, true);
            if (alone.order) alone.keepDoubt = true;
            return alone;
        }
        if (joined.size && !ruled) return sliceRow(r, cols, true);
        if (cols.some(c => c.runMerged && chunks.filter(ch => ch.some(t => t.end > c.runMerged.start && t.start < c.runMerged.end)).length > 1)) cells.doubt = cells.runDoubt = true;
        delete cells.pushed;
        if (joined.size) cells.joined = joined;
        return cells;
    }

    /**
     * sliceTable is tableColumns for a one-line header (#513): the
     * columns are headerSpans, each row's cells sliceRow's. A column with
     * no header word is col<i>. When most of a column's cells hold two
     * chunks (two values set apart by two spaces) and its header has two
     * or more words, the header is split at the word over where the second
     * chunks start, once. A cell still holding several chunks makes its
     * column wide: words with any spaces between them (wide).
     */
    /**
     * doubtOf finds the rows of a table, read by position (sliced, sliceRow's
     * per row), whose reading is a guess (#513). Returns a Map of row
     * index → the indexes of the columns in doubt (null: all of them). Otherwise a row is in doubt:
     *
     * - when sliceRow moved a cell off the column it stands under (doubt);
     * - when a cell of two or more words, one space apart, is in a column
     *   whose other cells are mostly one word each, beside a column that is
     *   empty in this row and holds a value in another row, and its word
     *   next to that column is of a kind that column's one-word values
     *   have and its own column's don't ("10301 n/a" under "VNI", with
     *   nothing under "Multicast-group"): it may hold its neighbour's
     *   value;
     * - when two cells one space apart are split where no column's edge
     *   is: the later doesn't start where most of its column's cells start,
     *   and the earlier doesn't end where most of its column's cells end
     *   ("core link to the branch office notconnect 1" across Name, Status
     *   and Vlan; "ATL1-AS3PR2 test" across Description and State). "Half
     *   Duplex 2950-S notconnect", whose last word starts where Status
     *   cells do, is no guess, nor is a right-aligned "a-full a-1000" or
     *   "unconf unconf" under "a-full  a-10G".
     */
    function doubtOf(sliced, spans = []) {
        const n = sliced.length ? sliced[0].length : 0;
        const span = cs => cs && { start: cs[0][0].start, end: cs[cs.length - 1][cs[cs.length - 1].length - 1].end };
        // Per column: how many rows hold it, how many with one word, and
        // where most of its cells start (or null).
        const cols = Array.from({ length: n }, (_, k) => {
            const starts = new Map();
            const ends = new Map();
            let filled = 0;
            let one = 0;
            const kinds = new Set(); // its one-word cells' value types
            sliced.forEach(row => {
                if (!row[k]) return;
                filled++;
                const words = row[k].flat();
                if (words.length === 1) {
                    one++;
                    kinds.add(tokType(words[0].text));
                }
                const sp = span(row[k]);
                starts.set(sp.start, (starts.get(sp.start) || 0) + 1);
                ends.set(sp.end, (ends.get(sp.end) || 0) + 1);
            });
            const most = m => {
                const [pos, count] = [...m].reduce((x, y) => (y[1] > x[1] ? y : x), [null, 0]);
                return count * 2 > filled ? pos : null;
            };
            return { filled, one, kinds, edge: most(starts), end: most(ends), alone: 0 };
        });
        // Per row, which cells touch the one before them (one space
        // between); per column, how many of its cells touch neither
        // neighbour (alone).
        const touches = sliced.map(row => {
            const t = new Array(n).fill(false);
            let before = null;
            row.forEach((cs, k) => {
                if (!cs) return;
                const sp = span(cs);
                if (before && sp.start - before.end === 1) t[k] = true;
                before = sp;
            });
            return t;
        });
        sliced.forEach((row, i) => {
            const t = touches[i];
            row.forEach((cs, k) => {
                const next = row.findIndex((x, j) => j > k && x);
                if (cs && !t[k] && !(next >= 0 && t[next])) cols[k].alone++;
            });
        });
        // Per column, for #816: its cells of several words standing apart
        // from the cell before (wide), and where its cells end with the
        // next cell apart (endsApart) or start apart from the cell before
        // (startsApart; startsSpaced only where two spaces or more set it
        // apart), each counted once per row.
        const wideApart = k => (row, i) => row[k] && row[k].flat().length > 1 && !touches[i][k];
        cols.forEach((c, k) => {
            c.wide = 0;
            c.endsApart = new Set();
            c.startsApart = new Set();
            c.startsSpaced = new Set();
            c.endsSpaced = new Set();
            sliced.forEach((row, i) => {
                if (!row[k]) return;
                if (wideApart(k)(row, i)) c.wide++;
                const sp = span(row[k]);
                const m = row.findIndex((x, q) => q > k && x);
                // (Or touching where both cells are one word: the word
                // count, not the text, forces that cut.)
                const one = x => x && x.flat().length === 1;
                const pv = (() => { for (let q = k - 1; q >= 0; q--) if (row[q]) return q; return -1; })();
                if (m < 0 || !touches[i][m] || (one(row[k]) && one(row[m]))) c.endsApart.add(sp.end);
                if (!touches[i][k] || (one(row[k]) && pv >= 0 && one(row[pv]))) c.startsApart.add(sp.start);
                if (!touches[i][k]) c.startsSpaced.add(sp.start);
                if (m < 0 || !touches[i][m]) c.endsSpaced.add(sp.end);
            });
        });
        // Per column: its cells' spans when each ends where its header
        // ends (a right-aligned column), else null.
        const endsAtHead = cols.map((c, k) => {
            const h = spans[k];
            const cs = sliced.filter(r => r[k]).map(r => span(r[k]));
            return h && h.words && h.words.length > 0 && cs.length > 0 && cs.every(x => x.end === h.end) ? cs : null;
        });
        const anyRightAligned = endsAtHead.map((cs, k) => !!cs && cs.some(x => x.start > spans[k].start));
        // A row of as many chunks as columns read off its columns (its
        // order reading, row.order) is read in order after all when both
        // readings agree, or each chunk fits its column's kind and the
        // position reading puts a value where its kind doesn't fit
        // ("DYNAMIC" under Ports, "100" under Forwarding). Kinds come
        // from rows not in doubt.
        const clean = sliced.filter(row => !row.doubt);
        // (A placeholder, "N/A", "--", tells nothing of a column's kind.)
        const placeholder = w => /^(?:n\/?a|none|-+|\*)$/i.test(w);
        // (Coarse kinds: a number, an address, a prefix, a MAC, or text.)
        const coarse = w => ({ int: 'num', sint: 'num', float: 'num', ip: 'ip', prefix: 'prefix', mac: 'mac' })[tokType(w)] || 'text';
        const kindsOf = (k, kind) => new Set(clean.filter(row => row[k] && row[k].flat().length === 1 && !placeholder(row[k].flat()[0].text)).map(row => kind(row[k].flat()[0].text)));
        const multiOf = k => clean.some(row => row[k] && row[k].flat().length > 1);
        const ck = Array.from({ length: n }, (_, k) => ({ kinds: kindsOf(k, coarse), fine: kindsOf(k, tokType), multi: multiOf(k) }));
        // (Whether a value sits wrong is judged by the fine kinds: "DYNAMIC"
        // is no "Et7"; whether it fits, by the coarse: "ISP1" is text.)
        const wrong = (words, k) => (words.length === 1 ? ck[k].fine.size > 0 && !placeholder(words[0].text) && !ck[k].fine.has(tokType(words[0].text)) : !ck[k].multi && ck[k].kinds.size > 0);
        const fits = (words, k) => (words.length === 1 ? ck[k].kinds.size === 0 || placeholder(words[0].text) || ck[k].kinds.has(coarse(words[0].text)) : ck[k].multi || ck[k].kinds.size === 0);
        // (With no row out of doubt there are no kinds: the order reading
        // stands when every chunk stands at or right of its place, values
        // printed past their columns ("Enabled  5  5" right of State and
        // Tout), never left of it ("spare  x", x inside Description).)
        // (Two chunks side by side under one column, but for the last, are
        // one value split by two spaces, "admin  down": no shift.)
        const rightward = row => row.stands.every((j, k) => j >= k && !(k > 0 && j === row.stands[k - 1] && j < n - 1));
        const shared = (row, k) => (k > 0 && row.stands[k - 1] === row.stands[k]) || (k + 1 < row.stands.length && row.stands[k + 1] === row.stands[k]);
        sliced.forEach((row, i) => {
            // (Nor a row in doubt for two chunks in a merged run: its
            // header was merged to say the table is not to be read, #1009.)
            if (!row.doubt || !row.order || row.runDoubt || row.keepDoubt) return;
            const order = row.order;
            const inOrder = order.every((c, k) => fits(c, k));
            // (A chunk standing under another column than its place, of a
            // kind that column's cells don't have: "100" under Forwarding.)
            // (A chunk that shares its column with a neighbour, perhaps one
            // value split by two spaces, sits wrong only by its coarse kind:
            // a number or address under text, not "unit" under "uplink1".)
            const coarseWrong = (words, j) => words.length === 1 && ck[j].kinds.size > 0 && !placeholder(words[0].text) && !ck[j].kinds.has(coarse(words[0].text));
            const misfit = order.some((c, k) => row.stands[k] !== k && row.stands[k] >= 0 && (shared(row, k) ? coarseWrong(c, row.stands[k]) : wrong(c, row.stands[k])));
            if ((clean.length === 0 && rightward(row)) || (inOrder && misfit)) {
                const read = order.map(c => [c]);
                read.forEach((c, k) => (row[k] = c));
                delete row.doubt;
            }
            delete row.order;
            delete row.stands;
        });
        const out = new Map();
        sliced.forEach((row, i) => {
            // (A row sliceRow read off its columns stays in doubt.)
            if (row.doubt) {
                out.set(i, null);
                return;
            }
            // (Otherwise a row with one word in every column reads the
            // same by position and by word order: no guess.)
            if (row.every(cs => cs && cs.length === 1 && cs[0].length === 1)) return;
            const unsure = new Set();
            // A one-word cell that runs past where the next column starts,
            // that column empty in this row and the row of fewer chunks
            // than columns ("long_name_swt.josh-vGi0/2"
            // across Device ID and Local Intf): whose word it is, or
            // whether it is two, is a guess.
            // (Only in a row of fewer chunks than columns: one of as many
            // reads in order, "65000.1001  46083" a wide AS.)
            const chunkCount = row.reduce((m, cs) => m + (cs ? cs.length : 0), 0);
            if (chunkCount < n) row.forEach((cs, k) => {
                if (!cs || k + 1 >= n || row[k + 1] || !spans[k + 1]) return;
                const w = cs.flat();
                if (w.length === 1 && w[0].start < spans[k + 1].start && w[0].end > spans[k + 1].start) unsure.add(k).add(k + 1);
            });
            // (The word at the cell's edge next to the empty column is of
            // a kind that column holds and the cell's column doesn't: "n/a"
            // beside "UnicastBGP", not beside numbers; a code "* i" before
            // an empty network is no overflow.)
            const from = (c, t) => c >= 0 && c < n && !row[c] && cols[c].filled > 0 && cols[c].kinds.has(tokType(t.text));
            row.forEach((cs, k) => {
                if (!cs || cs.length !== 1 || cs[0].length < 2) return;
                const others = cols[k].filled - 1;
                if (cols[k].one * 2 < others || others === 0) return;
                const words = cs[0];
                const own = t => cols[k].kinds.has(tokType(t.text));
                [[k - 1, words[0]], [k + 1, words[words.length - 1]]].forEach(([c, t]) => {
                    if (from(c, t) && !own(t)) unsure.add(k).add(c);
                });
            });
            // Two cells one space apart are split where a column's edge
            // is: the later starts where most of its column's cells start,
            // or the earlier ends where most of its column's end (a
            // right-aligned "unconf" under "a-10G").
            // A run of touching cells is still no guess when its words
            // can be read one way only: each cell is one word in a column
            // of one-word cells (numbers one space apart, "65009 26930508
            // 942614"), or each of its columns stands alone in another
            // row and each cell but the last is such a word, the last
            // taking the rest ("Port-channel200 copper trunk to the edge
            // …" across Port, Type and Description).
            const t = touches[i];
            const runs = [];
            row.forEach((cs, k) => {
                if (!cs) return;
                if (t[k] && runs.length) runs[runs.length - 1].push(k);
                else runs.push([k]);
            });
            const oneWord = k => cols[k].one - (row[k].flat().length === 1 ? 1 : 0) === cols[k].filled - 1;
            const single = k => oneWord(k) && row[k].flat().length === 1;
            // (A column holds a cell of several words standing apart, two
            // spaces or more from the cell before it, in another row.)
            const apartWide = (k, i) => cols[k].wide - (wideApart(k)(row, i) ? 1 : 0) > 0;
            const forced = run => run.every(single) || (run.every(k => cols[k].alone > 0) && run.slice(0, -1).every(single));
            runs.forEach(run => {
                if (run.length < 2) return;
                // A cell of several words in a run of touching cells,
                // whose column holds no such cell standing apart in
                // another row, is a guess (#816: "admin down 1" across
                // State and Count): its words are one space apart, as are
                // the cells, so where one cell ends is unknown, unless
                // both sides of each of its edges in the run sit where
                // their columns' cells do: the cell before ends where most
                // of its column's end and this one starts where most of
                // its own start ("auto Not Present" under a right-aligned
                // Speed and Type), and likewise after it. One side alone
                // proves nothing: "primary pool 6" has "pool" where
                // Count's cells start.
                // (Or the header proves it: the cell before ends before the
                // later column's header word starts and the later cell
                // starts at or after it, "administratively down down"
                // under Status and Protocol; "admin down 1", "down"
                // across Count's start, is no proof, and nor is "primary
                // pool 6" with "pool" at Count's start: a later cell of
                // several words may begin with the earlier cell's last.)
                // (An edge counts only where another row has a cell
                // standing apart at it, two spaces or more from its
                // neighbour: rows that all touch set no edge of their own.)
                // (Row i's own cells in the run touch, so they never count.)
                const endApart = (k, e) => cols[k].endsSpaced.has(e);
                const startApart = (k, st) => cols[k].startsSpaced.has(st);
                // (One cell is enough where another column of the table
                // is right-aligned too, a cell of it short of its header's
                // start: "Current" under "Receive State".)
                const rightAligned = k => !!endsAtHead[k] && (endsAtHead[k].length >= 2 || anyRightAligned.some((y, m) => y && m !== k));
                const proven = (x, y) => {
                    const a = span(row[run[x]]);
                    const b = span(row[run[y]]);
                    if (a.end === cols[run[x]].end && b.start === cols[run[y]].edge && endApart(run[x], a.end) && startApart(run[y], b.start)) return true;
                    // (Or the earlier column is right-aligned under its
                    // header: each of its cells, two or more, ends where
                    // its header ends, "Slow periodic" under "Transmit
                    // State" before "Collecting distributing".)
                    if (rightAligned(run[x]) && a.end === spans[run[x]].end) return true;
                    // (Or a rule of dashes fixes both: the earlier cell
                    // fills its run of dashes to the end and the later one
                    // starts where the next run starts, "Auto-1000full
                    // 1000Base SFP" under "------------- ------------".)
                    const hx = spans[run[x]];
                    const hy = spans[run[y]];
                    if (hx && hy && hx.ruled && hy.ruled && a.end === hx.end && b.start === hy.start) return true;
                    const h = spans[run[y]];
                    // (It proves the cut only where nothing else could take the
                    // later cell's first word: the earlier cell ends where its
                    // column's cells end, the later cell is one word, or the
                    // earlier cell already ran over an empty column between.)
                    const over = run[y] > run[x] + 1 && a.end > spans[run[x] + 1].start;
                    if (!(a.end === cols[run[x]].end || row[run[y]].flat().length === 1 || over)) return false;
                    return !!h && h.words && h.words.length > 0 && a.end < h.start && b.start >= h.start;
                };
                // (A cell of a column whose cells of several words stand
                // apart in other rows is read as one only where each cut
                // beside it lands where a column's cells start apart: its
                // own start, and the next cell's, or where the cell before
                // ends at or before the later column's header and the later
                // cell starts at or after it. "Routing Engine 0 REV 07"
                // with "REV" where Version's cells start, "*> i
                // 198.51.100.0/24 203.0.113.2" with the address past Next
                // Hop's header start; "admin down core b" with "down" a
                // space before Peer's cells and header is a guess.)
                const atHead = (x, y) => {
                    const h = spans[run[y]];
                    return !!h && h.words && h.words.length > 0 && span(row[run[x]]).end <= h.start && span(row[run[y]]).start >= h.start;
                };
                // (A start counts only where a cell stands two spaces or
                // more from the cell before it, #917 item 3: "fault lab",
                // "lab" one space before Peer, touches; its cut is forced
                // by its word count alone, and proves no column start for
                // "admin down core b".)
                const cut = (x, y) => cols[run[y]].startsSpaced.has(span(row[run[y]]).start) || atHead(x, y);
                const anchored = x => (x === 0 || cut(x - 1, x)) && (x + 1 === run.length || cut(x, x + 1));
                const guess = run.filter((k, x) => row[k].flat().length > 1 && !(apartWide(k, i) && anchored(x)) && !((x === 0 || proven(x - 1, x)) && (x + 1 === run.length || proven(x, x + 1))));
                // (A run pushed right, a cell before its last running past
                // where the next column starts, is still read with its last
                // cell taking the rest, forced: "Port-channel200 copper
                // trunk to the edge" across Port, Type and Description.)
                const pushed = run.slice(0, -1).some((k, x) => spans[run[x + 1]] && span(row[k]).end > spans[run[x + 1]].start);
                if (guess.length && !(pushed && forced(run))) {
                    guess.forEach(k => {
                        const x = run.indexOf(k);
                        unsure.add(k);
                        if (x > 0) unsure.add(run[x - 1]);
                        if (x + 1 < run.length) unsure.add(run[x + 1]);
                    });
                    return;
                }
                if (forced(run)) return;
                for (let x = 1; x < run.length; x++) {
                    const a = span(row[run[x - 1]]);
                    const b = span(row[run[x]]);
                    // (A one-word cell where its column's cells start,
                    // before the split, or end, after it, fixes it too:
                    // "198.51.100.0/24 203.0.113.2", a right-aligned
                    // "core a-1000".)
                    const one = k => row[k].flat().length === 1;
                    // (Or the kinds fix it: a one-word cell in a column of
                    // one-word cells, of a kind they have, beside a word of
                    // another kind: "198.51.100.0/24 203.0.113.2" under
                    // Next Hop's addresses.)
                    const kindOf = k => tokType(row[k].flat()[0].text);
                    const lastOf = k => { const w = row[k].flat(); return tokType(w[w.length - 1].text); };
                    const typed = (k, other) => one(k) && cols[k].one >= 2 && cols[k].one === cols[k].filled && cols[k].kinds.has(kindOf(k)) && !cols[k].kinds.has(other);
                    const backed = b.start === cols[run[x]].edge || a.end === cols[run[x - 1]].end ||
                        (one(run[x - 1]) && a.start === cols[run[x - 1]].edge) || (one(run[x]) && b.end === cols[run[x]].end) ||
                        typed(run[x], lastOf(run[x - 1])) || typed(run[x - 1], kindOf(run[x]));
                    if (!backed) unsure.add(run[x - 1]).add(run[x]);
                }
            });
            if (unsure.size) out.set(i, unsure);
        });
        return out;
    }

    function sliceTable(H, rows, rule) {
        let cols = headerSpans(H, rows, rule);
        let sliced = rows.map(r => sliceRow(r, cols));
        const words = tokensOf(H.raw);
        const split = new Set();
        cols.forEach((c, k) => {
            const full = sliced.filter(cs => cs[k]);
            const two = full.filter(cs => cs[k].length > 1);
            if (c.words.length < 2 || two.length * 2 <= full.length) return;
            const at = two.map(cs => cs[k][1][0].start).sort((x, y) => x - y)[two.length >> 1];
            const within = words.filter(w => w.start > c.start && w.start < c.end);
            const w = within.find(x => at >= x.start && at < x.end) || (within.length ? within.reduce((x, y) => (Math.abs(y.start - at) < Math.abs(x.start - at) ? y : x)) : null);
            if (w) split.add(words.indexOf(w));
        });
        if (split.size) {
            cols = headerSpans(H, rows, rule, split);
            sliced = rows.map(r => sliceRow(r, cols));
        }
        const names = columnNames(cols.map((c, i) => cellName(c.words) || `col${i + 1}`), cols.map(c => spellOf(c.words)));
        cols.forEach((c, i) => {
            c.name = names[i];
        });
        const wide = new Set();
        // (Columns wide by a joined chunk, #1009: see pinned.)
        const joinWide = new Set();
        const doubt = doubtOf(sliced, cols);
        // A column with no header word inside a headed column's span (after
        // its start, before the next headed column's: "-" of "FULL/  -"
        // between State and Dead Time, "unit" of "spare  unit" under
        // Name): whether its words are that column's or a column of their
        // own is a guess, so a row with a value there is in doubt. (One
        // left of the first header, status codes, or right of the last is
        // no guess.)
        cols.forEach((c, k) => {
            if (c.words.length) return;
            const prev = cols.slice(0, k).map((x, j) => (x.words.length ? j : -1)).filter(j => j >= 0).pop();
            // (Past the last headed column, words continue it: a second
            // port under Ports.)
            if (prev === undefined || !cols.slice(k + 1).some(x => x.words.length)) return;
            sliced.forEach((row, i) => {
                if (!row[k]) return;
                const was = doubt.has(i) ? doubt.get(i) : new Set();
                if (was) was.add(prev).add(k);
                doubt.set(i, was);
            });
        });
        const cellRows = rows.map((r, i) => {
            const cells = {};
            sliced[i].forEach((chunks, k) => {
                if (!chunks) return;
                // (A row in doubt makes no column wide, #513.)
                if (chunks.length > 1 && !doubt.has(i)) wide.add(cols[k].name);
                if (chunks.length > 1 && !doubt.has(i) && sliced[i].joined && sliced[i].joined.has(k)) {
                    joinWide.add(cols[k].name);
                    if (joinRead) joinRead.add(r);
                }
                cells[cols[k].name] = chunks.flat().map(t => t.text);
            });
            // (unsure: the columns in doubt, by name; null for all.)
            const unsure = doubt.get(i);
            return { line: r, cells, doubt: doubt.has(i), unsure: unsure ? new Set([...unsure].map(k => cols[k].name)) : null };
        });
        // (heads: each column's header words, one space apart, for a
        // column() check, #838.)
        return { names: cols.map(c => c.name), rows: cellRows, wide, joinWide, heads: cols.map(c => c.words.join(' ')) };
    }

    // ------------------------------------------------------ template model

    // A template line whose text starts "##" is a comment to TTP (#597.7):
    // on a void line, such a first word is written as an ignore() of
    // itself (addVoid). ignore() is for void groups only (the allowlist),
    // so a data line starting "##" is written as before.
    const COMMENT_LEAD = /^##/;

    /**
     * A template line is {indent, parts}, each part a literal {lit} or a
     * variable {name, type, start?, exclude?, opt?, glue?}. An opt variable may
     * capture nothing (an empty table cell, #513): its pattern is made
     * optional. A glue variable is written with no space before it: it
     * and the variable before it read one word (#605).
     */
    function renderLine(tl) {
        const parts = tl.parts.map(p => {
            if (p.lit !== undefined) return xmlText(p.lit);
            const reArg = re => ` | re("${xmlText(re.replace(/\\/g, '\\\\'))}")`;
            let cap;
            // A rest-of-line value that may be empty has its optional
            // pattern already (OPT_TEXT_RE).
            if (p.opt && p.rest) cap = reArg(p.re);
            // A capture with whole-word excludes reads its <vars> regex of
            // its pattern's words but those (#688, notWordVars).
            else if (p.notVar) cap = ` | re("${p.notVar}")`;
            // (A guard column's no-number word, #825 item 2: a <vars> regex.)
            else if (p.type === 're' && p.re === PIPE_NO_NUMBER) cap = ` | re("${p.opt ? 'OPT_' : ''}${PIPE_NO_NUMBER_VAR}")`;
            // An optional MAC is SIM's MAC regex, which has "|", made
            // optional: a <vars> regex read as re("OPT_MAC") (#561).
            else if (p.opt && p.type === 'mac' && tl.vars) cap = ` | re("${OPT_MAC}")`;
            else if (p.opt) cap = reArg(`(?:${p.type === 're' ? p.re : OPT[p.type]})?`);
            else if (p.type === 'cell' && (p.words || p.noDigit || p.noEq || p.letters)) cap = reArg(cellRegex(p.words || [1, Infinity], p.noDigit, p.noEq, p.letters));
            else if (p.type === 'wide' && p.words) cap = reArg(cellRegex(p.words, false, false, false, ' +'));
            // (A word with no digit, #513: narrowKinds' for unseen rows.)
            else if (p.type === 'word' && p.noDigit) cap = reArg('[^\\s\\d]+');
            // (A column with a leading-zero sample value, #991: its
            // pattern, with no to_int, so the value keeps its text.)
            else if (p.zeros && p.type === 'int') cap = ' | DIGIT';
            else if (p.zeros && p.type === 'sint') cap = reArg('-?\\d+');
            else cap = p.type === 're' ? reArg(p.re) : CAPTURE[p.type];
            // A key with a digit is captured (its digits are then inside a
            // variable for gate 1), glued to its "=" and value (#519).
            const pre = !p.prefix ? '' : p.keyName ? `{{ ${p.keyName}${reArg(reLiteral(p.prefix.slice(0, -1)))} }}=` : xmlText(p.prefix);
            let s = `${pre}{{ ${p.name}${cap}`;
            // One exclude() per word (#590): a capture may drop several headers.
            if (p.notVar === undefined) (p.exclude || []).forEach(w => (s += ` | exclude("${w}")`));
            // (Allowlist v6's notequal(), #889: placeNotequal's.)
            (p.notequal || []).forEach(w => (s += ` | notequal("${w}")`));
            // (gottp's column check, #838: pinColumns'.)
            if (p.column) s += ` | column("${p.column}")`;
            if (p.lookup) s += ` | lookup("${p.lookup.table}", add_field="${p.lookup.field}")`;
            if (p.join) s += ' | joinmatches | to_list';
            if (p.start) s += ' | _start_';
            // (A line whose literal digits TTP reads as written, #519.)
            if (tl.exact && p === tl.parts.find(x => x.lit === undefined)) s += ' | _exact_';
            // Text glued after the value: a closing quote, a separator (#517).
            return s + ' }}' + (p.suffix ? xmlText(p.suffix) : '');
        });
        if (tl.startIndicator) parts.push('{{ _start_ }}');
        // A capture glued to the one before it (#605: "[{{ distance }}/{{
        // metric }}]") has no space before it.
        return tl.indent + parts.map((x, k) => (k > 0 && tl.parts[k] && tl.parts[k].glue ? '' : k > 0 ? ' ' : '') + x).join('');
    }

    // Literal sample text in a template is XML text, so "&", "<" and ">"
    // are written as entities (a bare "<" would start a tag), which gottp
    // and Python TTP both read back as the text.
    const xmlText = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');

    // Words that aren't written as literal template text (#493): those
    // holding "{{" or "}}", which TTP reads as a variable's bounds and which
    // can't be escaped. Such a word is captured on a data line and ignored
    // with a literal ignore("<regex>") on a void line (gate 1's
    // ignore-pattern rule allows a literal regex). Tag-like text ("<group>",
    // "</b>", "<br/>") is written as escaped literal text (xmlText): gottp
    // and Python TTP read &lt;b&gt; as text, not as a tag, and gottp's
    // unknown-tag warning skips it (#499).
    const UNSAFE = /\{\{|\}\}/;
    // ignoreLiteral is {{ ignore("<tok as a literal regex>") }}, or null
    // when tok can't be written in one: "|" splits the variable's
    // functions, and a word holding both quote characters can't be quoted.
    // A word with '"' is quoted with "'". gottp and Python TTP 0.10.1 both
    // match these literally.
    function ignoreLiteral(tok) {
        if (tok.includes('|')) return null;
        const q = tok.includes('"') ? "'" : '"';
        if (tok.includes(q)) return null;
        // Each metacharacter is escaped with a backslash, and every
        // backslash in the regex is written twice in the argument, as
        // sepRegex's are.
        const re = tok.replace(/[.*+?^${}()[\]<>\\]/g, '\\$&').replace(/\\/g, '\\\\');
        return `{{ ignore(${q}${xmlText(re)}${q}) }}`;
    }

    // The simulation matches template lines against sample lines token by
    // token, never with one regex for the whole line: adjacent "\S+" and
    // "\S+(?: \S+)*" parts in one regex backtrack exponentially on a long
    // line they don't match (#523). Each token is tested on its own against
    // its part's anchored pattern, and a phrase's extent is searched with a
    // memo, so one match costs at most parts × tokens² steps.
    const SIM_TOKEN = Object.fromEntries(Object.entries(SIM).filter(([k]) => !multiWord(k)).map(([k, v]) => [k, new RegExp(`^(?:${v})$`)]));

    // The most simulation steps one heuristicTemplate call may take. Past
    // it the heuristic stops simulating and builds a simpler template
    // (BudgetExceeded), so it returns within a bounded time for any input.
    const SIM_BUDGET = 1e7;

    class BudgetExceeded extends Error {}

    const shapeRegexes = new Map();
    /** shapeRegex is the anchored JavaScript regex of a re() shape. */
    function shapeRegex(re) {
        if (!shapeRegexes.has(re)) shapeRegexes.set(re, new RegExp(`^(?:${re})$`));
        return shapeRegexes.get(re);
    }

    // The current call's budget: {steps, limit}, or null when unlimited.
    let budget = null;

    // Whether the current heuristicTemplate call may write notequal(): its
    // opts.allowlistVersion is 6 or later (#889). Under version 5 or older,
    // or none given, templates are as before.
    let allowNotequal = false;

    function spend(n) {
        if (!budget) return;
        if (budget.out) throw new Error('simulation after the budget ran out');
        budget.steps += n;
        if (budget.steps > budget.limit) throw new BudgetExceeded('the heuristic ran out of simulation steps');
    }

    /** simTokens is a sample line's indent and its words, split on spaces and tabs as the simulation's separators are. */
    function simTokens(raw) {
        const toks = [];
        const re = /[^ \t]+/g;
        let m;
        while ((m = re.exec(raw))) toks.push({ text: m[0], start: m.index, end: m.index + m[0].length });
        return { raw, indent: toks.length ? raw.slice(0, toks[0].start) : raw, toks };
    }

    /** simLine is simTokens, kept for the call (its budget's cache). */
    function simLine(raw) {
        const cache = budget && budget.cache;
        let s = cache && cache.get(raw);
        if (!s) {
            s = simTokens(raw);
            if (cache) cache.set(raw, s);
        }
        return s;
    }

    const simPartsOf = new WeakMap();
    /**
     * simParts is template line tl's parts as the simulation matches them,
     * worked out once per line: a literal with spaces in it is several
     * words. fixed is how many of them are one word each (not a phrase,
     * a cell or optional); need is how many words a match takes at least.
     * The variable parts are tl's own, so a change to one (its type, an
     * exclude) is seen.
     */
    function simParts(tl) {
        let sp = simPartsOf.get(tl);
        // (A "|" table's line, pipeMatch's, is tried on any line at its
        // indent: one phrase part.)
        if (tl.pipe) return { parts: [{ type: 'cell' }], fixed: 0, need: 1 };
        if (!sp || sp.of !== tl.parts || sp.n !== tl.parts.length) {
            const parts = [];
            tl.parts.forEach(p => {
                if (p.lit !== undefined) p.lit.split(/[ \t]+/).filter(Boolean).forEach(w => parts.push({ lit: w }));
                else if (p.glue && parts.length && parts[parts.length - 1].lit === undefined) {
                    // Captures glued into one word (#605): one part.
                    const prev = parts[parts.length - 1];
                    if (prev.compound) prev.compound.push(p);
                    else parts[parts.length - 1] = { compound: [prev, p] };
                } else parts.push(p);
            });
            sp = { of: tl.parts, n: tl.parts.length, parts, fixed: parts.filter(p => !multiWord(p.type) && !p.rest && !p.opt && !p.span).length, need: parts.filter(p => !p.opt).length };
            simPartsOf.set(tl, sp);
        }
        return sp;
    }

    /**
     * simMatch matches template line tl against a sample line (its raw
     * text, trailing space removed) as TTP's line regex would: the indent
     * exactly, each literal a whole word, each typed variable one word of
     * its pattern, a phrase one or more words joined by single spaces
     * (shortest first, as ORPHRASE's lazy repeat), a table cell the same
     * but longest first (its greedy re()), and an opt variable its
     * pattern's words or, failing that, nothing (#513). Returns each
     * variable's captured text in order, or null.
     */
    function simMatch(tl, raw) {
        // Every call is a step, also one that returns at once: the calls,
        // not only the steps inside one, must be bounded (#523).
        spend(1);
        if (tl.pipe) return pipeMatch(tl, raw);
        const s = simLine(raw);
        if (s.indent !== tl.indent) return null;
        const toks = s.toks;
        const { parts, fixed, need } = simParts(tl);
        if (parts.length === 0) return toks.length === 0 ? [] : null;
        if (toks.length < need || (fixed === parts.length && toks.length !== parts.length)) return null;
        // A variable with a prefix (":" glued to a padded label's value,
        // #509) matches a word that starts with it, and captures the rest.
        // Text glued after it (a closing quote, a separator, #517) ends the
        // word, and isn't captured.
        const value = (p, t) => {
            let v = t.text;
            if (p.prefix) {
                if (!v.startsWith(p.prefix)) return null;
                v = v.slice(p.prefix.length);
            }
            if (p.suffix) {
                if (!v.endsWith(p.suffix)) return null;
                v = v.slice(0, v.length - p.suffix.length);
            }
            return v;
        };
        const one = (p, t) => {
            if (p.lit !== undefined) return t.text === p.lit;
            if (p.compound) return compoundCaps(p, t.text) !== null;
            const v = value(p, t);
            if (v !== null && p.type === 'word' && p.noDigit && /\d/.test(v)) return false;
            // (A header word of a whole-word exclude is no word of its pattern, #688.)
            if (v !== null && p.exclude && wholeMode(p) && p.exclude.includes(v)) return false;
            return v !== null && (p.type === 're' ? shapeRegex(p.re) : SIM_TOKEN[p.type]).test(v);
        };
        // One word per part: matched in a loop, not by recursion (a line of
        // thousands of words overflowed the stack, #557).
        if (fixed === parts.length) {
            const out = [];
            for (let i = 0; i < parts.length; i++) {
                spend(1);
                if (!one(parts[i], toks[i])) return null;
                if (parts[i].compound) out.push(...compoundCaps(parts[i], toks[i].text));
                else if (parts[i].lit === undefined) out.push(value(parts[i], toks[i]));
            }
            return out;
        }
        const failed = new Set();
        const caps = [];
        // The single-spaced run of words from ti: its end (exclusive).
        const run = ti => {
            let end = ti + 1;
            if (!/^\S+$/.test(toks[ti].text)) end = ti;
            while (end > ti && end < toks.length && toks[end].start - toks[end - 1].end === 1 && s.raw[toks[end - 1].end] === ' ' && /^\S+$/.test(toks[end].text)) end++;
            return end;
        };
        const go = (pi, ti) => {
            if (pi === parts.length) return ti === toks.length;
            const key = pi * (toks.length + 1) + ti;
            if (failed.has(key)) return false;
            const p = parts[pi];
            // An opt variable may match nothing, unless text is glued to it.
            const skip = p.opt && !p.prefix && !p.suffix && !p.rest;
            if (ti >= toks.length) {
                // Only an opt variable can match no word.
                if (skip && go(pi + 1, ti)) {
                    caps.push('');
                    return true;
                }
                failed.add(key);
                return false;
            }
            spend(1);
            const glue = (p.prefix || '') + (p.suffix || '');
            if (glue && (p.opt || p.type === 'quoted') && !p.rest && toks[ti].text === glue) {
                // An empty value glued to its key ("private-key= ", #519),
                // or to its quotes or separator ('"",', "VID:,", #517).
                if (go(pi + 1, ti + 1)) {
                    caps.push('');
                    return true;
                }
            } else if (p.type === 'quoted' || p.type === 'pcell') {
                // A pair's value (#517): from a word that starts with the
                // text glued before it to one that ends with the text glued
                // after it, the longest first (greedy); a quoted value holds
                // no quote, a pcell single-spaced words with no "," or ";".
                const pre = p.prefix || '';
                const suf = p.suffix || '';
                if (toks[ti].text.startsWith(pre)) {
                    const from = toks[ti].start + pre.length;
                    const pat = shapeRegex(SIM[p.type]);
                    for (let e = p.type === 'quoted' ? toks.length : run(ti); e > ti; e--) {
                        spend(1);
                        const to = toks[e - 1].end - suf.length;
                        if (to < from || !toks[e - 1].text.endsWith(suf)) continue;
                        const text = s.raw.slice(from, to);
                        if (pat.test(text) && go(pi + 1, e)) {
                            caps.push(text);
                            return true;
                        }
                    }
                }
            } else if (p.type === 'cell' || p.type === 'wide' || p.type === 'kv') {
                // A table cell (#513): the longest run first, as its greedy
                // re() takes; a wide one runs across any spaces; a key=value
                // value (#519) stops before a word with "=".
                const v = value(p, toks[ti]);
                let end = p.type === 'wide' ? toks.length : run(ti);
                if (p.type === 'kv') {
                    end = ti + 1;
                    while (end < toks.length && !toks[end].text.includes('=')) end++;
                }
                const [lo, hi] = p.words || [1, Infinity];
                // (A cell of words with no digit, #520, ends before one.)
                if (p.noDigit) for (let k = ti; k < end; k++) if (/\d/.test(toks[k].text)) end = k;
                // (A cell of words each with a letter, #605 review.)
                if (p.letters) for (let k = ti; k < end; k++) if (!/[A-Za-z]/.test(toks[k].text)) end = k;
                // (A key=value row's flags, #519, end before a word with "=".)
                if (p.noEq) for (let k = ti; k < end; k++) if (toks[k].text.includes('=')) end = k;
                // (A cell's header of a whole-word exclude is no cell of it, #688.)
                const whole = p.exclude && wholeMode(p);
                for (let e = Math.min(end, ti + hi); v && e >= ti + lo; e--) {
                    spend(1);
                    const text = [v].concat(toks.slice(ti + 1, e).map(t => t.text)).join(' ');
                    if (whole && p.exclude.includes(text)) continue;
                    if (go(pi + 1, e)) {
                        caps.push(text);
                        return true;
                    }
                }
            } else if (p.span) {
                // A date-time or duration (#514): words from ti, the
                // longest first (its greedy pattern), at most MAX_SPAN, with
                // the text glued before and after it.
                const pre = p.prefix || '';
                const suf = p.suffix || '';
                if (toks[ti].text.startsWith(pre)) {
                    const from = toks[ti].start + pre.length;
                    const pat = shapeRegex(p.re);
                    for (let e = Math.min(toks.length, ti + MAX_SPAN); e > ti; e--) {
                        spend(1);
                        const to = toks[e - 1].end - suf.length;
                        if (to <= from || !toks[e - 1].text.endsWith(suf)) continue;
                        const text = s.raw.slice(from, to);
                        if (pat.test(text) && go(pi + 1, e)) {
                            caps.push(text);
                            return true;
                        }
                    }
                }
            } else if (p.rest) {
                // The rest of the line (a padded label's whole value, #509):
                // words separated by spaces, or nothing when it may be empty.
                if (pi === parts.length - 1) {
                    const v = value(p, toks[ti]);
                    const text = v === null ? null : s.raw.slice(toks[ti].end - v.length, toks[toks.length - 1].end);
                    if (text !== null && (text === '' ? p.opt : /^\S/.test(text) && !/\t/.test(text))) {
                        caps.push(text);
                        return true;
                    }
                }
            } else if (p.type !== 'phrase') {
                if (one(p, toks[ti]) && go(pi + 1, ti + 1)) {
                    // (caps are reversed at the end: a compound's go in last first.)
                    if (p.compound) caps.push(...compoundCaps(p, toks[ti].text).reverse());
                    else if (p.lit === undefined) caps.push(value(p, toks[ti]));
                    return true;
                }
            } else {
                // ORPHRASE is lazy (\S+|(?:\S+ {1})+?\S+): the shortest run of
                // single-spaced words first.
                const end = run(ti);
                for (let e = ti + 1; e <= end; e++) {
                    spend(1);
                    if (go(pi + 1, e)) {
                        caps.push(toks.slice(ti, e).map(t => t.text).join(' '));
                        return true;
                    }
                }
            }
            // An opt variable that matched no word here may match nothing.
            if (skip && go(pi + 1, ti)) {
                caps.push('');
                return true;
            }
            failed.add(key);
            return false;
        };
        if (!go(0, 0)) return null;
        return caps.reverse();
    }

    const compoundRes = new Map();
    /**
     * compoundCaps matches word against a compound sim part (captures
     * glued into one word, #605), each capture its pattern with the text
     * glued around it: the captured values in order, or null.
     */
    function compoundCaps(p, word) {
        const esc = x => (x || '').replace(/[.*+?^${}()|[\]\\/]/g, '\\$&');
        const src = '^' + p.compound.map(q => `${esc(q.prefix)}(${q.type === 're' ? `(?:${q.re})` : `(?:${SIM[q.type]})`})${esc(q.suffix)}`).join('') + '$';
        if (!compoundRes.has(src)) compoundRes.set(src, new RegExp(src));
        const m = compoundRes.get(src).exec(word);
        return m ? m.slice(1) : null;
    }

    /** Group: {name, list, lines: [templateLine], children: [Group], key}. */
    function newGroup(name, list) {
        return { name, list, lines: [], children: [] };
    }

    // nextSuffix is, per set of names, the next suffix to try for each base
    // name: a set only grows, so every suffix below it is taken, and a base
    // wanted n times costs O(n), not O(n²) (#509).
    const nextSuffix = new WeakMap();

    /** freeName is want, or want_<k> with the smallest k ≥ 2 not in names; it adds it to names. */
    function freeName(names, want) {
        let name = want;
        if (names.has(name)) {
            if (!nextSuffix.has(names)) nextSuffix.set(names, new Map());
            const next = nextSuffix.get(names);
            let k = next.get(want) || 2;
            while (names.has(`${want}_${k}`)) k++;
            next.set(want, k + 1);
            name = `${want}_${k}`;
        }
        names.add(name);
        return name;
    }

    function uniqueName(group, want) {
        group.names = group.names || new Set();
        return freeName(group.names, want || 'value');
    }

    // The most words a statement value's name takes from its segment.
    const SEGMENT_WORDS = 3;

    // A protocol or standard named with a digit (#770 item 4): "IPv6",
    // "OSPFv3", "802.1Q", "L2". Text, not a value, when the same in every
    // line, leading a list's line ("IPv6 access list EDGE").
    const FAMILY_WORD = /^(?:IPv[46]|(?:OSPF|RIP|SNMP|IGMP|MLD|VRRP|NTP|SSH|TLS|PIM|LDP|BFD)v\d|802\.\d+[A-Za-z]*|L[2-4])$/;

    // Words that are values, never names (#518): states, modes, "none".
    const VALUE_WORDS = new Set(['up', 'down', 'full', 'half', 'auto', 'connected', 'notconnect', 'disabled', 'enabled', 'disable', 'enable', 'none', 'true', 'false', 'yes',
        'on', 'off', 'active', 'inactive', 'unknown', 'never', 'ok', 'administratively', 'unsupported', 'supported', 'unset']);
    // A unit word: what a number measures or counts by (#516): "bytes",
    // "Kbit/sec", "usec", "%", "dBm". A unit names its number only with
    // the label words before it ("MTU 1500 bytes" → mtu_bytes), or with
    // the label of the sentence's segment before when it has none
    // ("input rate 0 bits/sec, 0 packets/sec" → input_rate_packets_sec).
    const UNIT_WORD = /^(?:[kmgt]?(?:bits?|bytes?|bps)|[a-z%]+\/[a-z]+|%|dbm?v?|dbi|m?w|m?v|ma|[mun]?secs?|ms|us|ns|seconds?|minutes?|mins?|hours?|hrs?|days?|weeks?|years?|[kmg]?pps|[kmg]?hz|rpm|celsius|degrees?|kb|mb|gb|tb)$/i;
    // A time unit after a number that starts a longer phrase: "5 minute
    // input rate" (#516).
    // The singular only: "20 minutes and 20 seconds" is no interval.
    const INTERVAL_UNIT = /^(?:second|minute|hour|sec|min)$/i;

    /** nameWord is a literal part's word for a name (brackets and a trailing ",.:;" dropped), or '' (no literal, a number, a value word). */
    function nameWord(q) {
        if (!q || q.lit === undefined || q.noName) return '';
        const w = q.lit.replace(/^[([]+/, '').replace(/[)\],.:;]+$/, '');
        if (!/^[A-Za-z%][A-Za-z_/%-]*$/.test(w) || VALUE_WORDS.has(w.toLowerCase())) return '';
        return w;
    }

    const nameOf = words => snake(words.map(w => (w === '%' ? 'percent' : w)).join(' '));

    /**
     * segmentsOf is each part's segment of a sentence (#516): a "," ";" "|"
     * or closing bracket ends one (after the word it's glued to), and an
     * opening bracket starts one ("Received 0 broadcasts (7 multicasts)").
     */
    function segmentsOf(parts) {
        let seg = 0;
        return parts.map((p, idx) => {
            const head = p.lit !== undefined ? p.lit : p.prefix || '';
            const tail = p.lit !== undefined ? p.lit : p.suffix || '';
            // A word in brackets of its own ("(c)") is one word of the segment.
            const whole = p.lit !== undefined && /^[([].*[)\]][,;]?$/.test(p.lit);
            if (idx > 0 && /^[([]/.test(head) && !whole) seg++;
            const s = seg;
            if (/[;,|]$/.test(tail) || (/[)\]]$/.test(tail) && !whole)) seg++;
            return s;
        });
    }

    /**
     * counterNames names the values of a sentence (#516), each from the
     * words of its own segment: the label words before it (less a unit
     * word that belongs to the value before), plus, for a number that is
     * the segment's last value, the one word after it, else the words
     * after it when there are none before ("MTU 1500 bytes" → mtu_bytes,
     * "0 input errors" → input_errors, "Received 0 broadcasts" →
     * received_broadcasts). A segment of a number and a unit only takes
     * the label of the segment before ("0 packets/sec" → input_rate_
     * packets_sec). "5 minute input rate" names the 5 load_interval.
     * Returns, per part index, the name wanted, or '' when the segment
     * has no word to give.
     */
    // An ACL rule's action after its sequence number ("10 permit tcp any
    // …"): the words after the number are the rule, not its name.
    const ACL_ACTION = /^(?:permit|deny|remark|evaluate|dynamic|reflect)$/i;

    // Words of an ACL rule that are its values, never names (#601 item 8):
    // the protocol after the action, and "any" (any address); before the
    // action, "extended" and "standard" (the list's type).
    const ACL_VALUE = /^(?:ip|ipv6|tcp|udp|icmp|icmpv6|igmp|gre|esp|ah|ahp|pim|ospf|eigrp|sctp|nos|pcp|any)$/i;

    /**
     * aclRule reads parts as an ACL rule (#601 item 8): an ACL action word
     * ("permit", "deny", …) that is the line's first word, after nothing
     * but captures and words with no letter ("10 permit tcp any …",
     * "permit 10 …"), or a lower-case "permit"/"deny" after a rule's lead
     * word (ACL_LEAD) with no label before it ("access-list OUT line 1
     * extended permit …", "seq 5 deny …", "route-map EDGE permit 10").
     * Its action, protocol and "any" are the rule's values:
     * they name nothing ("{{ permit }} permit …" named the rule's number
     * from its action). Returns {words: [part index] to name nothing, seq:
     * the index of a whole number right before or after the action (the
     * rule's sequence number), or -1, at: the action's index, lead: names
     * the lead may not give, its action and "seq"}, or null.
     */
    // Words that lead an ACL, route-map or prefix-list rule before its
    // action ("access-list OUT line 1 extended permit …", "route-map EDGE
    // permit 10", "seq 5 deny 192.0.2.0/24").
    const ACL_LEAD = /^(?:access-list|route-map|seq|extended|standard)$/;

    /** aclLead reports whether tokens read as an ACL rule led by its action: "permit"/"deny", then a protocol, "any" or "host", an address or a number. */
    function aclLead(toks) {
        if (toks.length < 2 || !/^(?:permit|deny)$/.test(toks[0].text)) return false;
        const w = toks[1].text;
        const next = toks[2] ? toks[2].text : '';
        const addrWord = x => ACL_VALUE.test(x) || /^host$/i.test(x) || ['ip', 'prefix'].includes(tokType(x));
        return addrWord(w) || (/^\d+$/.test(w) && (!next || addrWord(next)));
    }

    function aclRule(parts) {
        let a = parts.findIndex(p => p.lit !== undefined && /[A-Za-z]/.test(p.lit));
        if (a < 0) return null;
        if (!ACL_ACTION.test(parts[a].lit)) {
            // Or a lower-case action after a rule's lead word, no label
            // (no word glued to ":" or "=") before it.
            const b = parts.findIndex(p => p.lit !== undefined && /^(?:permit|deny)$/.test(p.lit));
            if (b < 0 || !parts.slice(0, b).some(p => p.lit !== undefined && ACL_LEAD.test(p.lit)) || parts.slice(0, b).some(p => p.lit !== undefined && /[:=]/.test(p.lit))) return null;
            a = b;
        }
        // A real rule's shape: the action, then a protocol (literal, or
        // captured before "any", "host" or an address), an address, "any"
        // or "host", or a sequence number by it ("Evaluate interval
        // 5 seconds" is a sentence, review of #764).
        const nx = parts[a + 1];
        const numBefore = a > 0 && parts[a - 1].lit === undefined && parts[a - 1].type === 'int';
        const addr = q => q && (q.lit !== undefined ? ACL_VALUE.test(q.lit) || /^host$/i.test(q.lit) : ['ip', 'prefix'].includes(q.type));
        // A number after the action is a sequence number when it ends the
        // line ("route-map EDGE permit 10") or a protocol, address, "any"
        // or "host" follows it; else a counter ("Permit 4000 Deny 12",
        // "permit 4000 hits", review 2 of #764).
        const seqAfter = nx && nx.lit === undefined && nx.type === 'int' && !nx.prefix && !nx.suffix && (a + 2 === parts.length || addr(parts[a + 2]));
        // (A protocol captured, its values differing: "deny {{ … }} any any".)
        const shaped = numBefore || seqAfter || (nx && (nx.lit !== undefined ? addr(nx) : ['ip', 'prefix'].includes(nx.type) || (nx.type !== 'int' && addr(parts[a + 2])) || (nx.type === 'phrase' && /^(?:permit|deny)$/.test(parts[a].lit))));
        if (!shaped) return null;
        const words = [a];
        parts.forEach((p, k) => p.lit !== undefined && ((k > a && ACL_VALUE.test(p.lit)) || (k < a && /^(?:extended|standard)$/.test(p.lit))) && words.push(k));
        const whole = k => parts[k] && parts[k].lit === undefined && parts[k].type === 'int' && !parts[k].prefix && !parts[k].suffix;
        const noWords = k => parts.slice(0, k).every(p => p.lit === undefined || !/[A-Za-z]/.test(p.lit));
        // The number before the action ("10 permit …"), or right after it
        // as seqAfter reads it ("permit 10 any", "route-map EDGE permit 10").
        const seq = a > 0 && whole(a - 1) && noWords(a - 1) ? a - 1 : seqAfter ? a + 1 : -1;
        return { words, seq, at: a, lead: new Set([snake(parts[a].lit), 'seq']) };
    }

    function counterNames(parts, opts = {}) {
        const seg = segmentsOf(parts);
        const vars = [];
        // A captured unit right after a number is that number's: it is
        // named <number's name>_unit, and is no value of the segment.
        const units = new Map(); // unit part index → number part index
        parts.forEach((p, i) => {
            if (p.lit !== undefined) return;
            if (p.unit && i > 0 && ['int', 'sint', 'float'].includes(parts[i - 1].type) && seg[i - 1] === seg[i]) units.set(i, i - 1);
            else vars.push(i);
        });
        const out = new Map();
        let label = [];
        const clean = ws => ws.filter(w => w && w.length > 1 && !STOPWORDS.has(w.toLowerCase()));
        // The words after a value name it ("135 unknown protocol drops"),
        // but for an ACL rule's sequence number ("10 permit tcp any …") or
        // the number leading a line of a sequence-numbered list (opts.seq,
        // "20 set local-preference 200"): those words are the rule.
        const ruleAfter = (idx, at) => (ACL_ACTION.test(nameWord(parts[at]) || '') && parts.slice(0, idx).every(p => p.lit === undefined || !/[A-Za-z]/.test(p.lit))) || (opts.seq && idx === vars[0] && idx === 0);
        vars.forEach((idx, n) => {
            const prevVar = n > 0 && seg[vars[n - 1]] === seg[idx];
            const nextVar = n + 1 < vars.length && seg[vars[n + 1]] === seg[idx];
            let from = idx;
            while (from > 0 && seg[from - 1] === seg[idx] && parts[from - 1].lit !== undefined) from--;
            let before = parts.slice(from, idx).map(nameWord);
            // The word right after the value before is its unit.
            if (prevVar && before.length && UNIT_WORD.test(before[0])) before = before.slice(1);
            before = clean(before).slice(-SEGMENT_WORDS);
            // A captured unit after the number: the words after it.
            const unitVar = units.has(idx + 1);
            let to = idx + (unitVar ? 2 : 1);
            const at = to;
            while (to < parts.length && seg[to] === seg[idx] && parts[to].lit !== undefined) to++;
            const afterAll = parts.slice(at, to).map(nameWord);
            const numeric = ['int', 'sint', 'float'].includes(parts[idx].type);
            // The words after a value name it only for a number or a word
            // with a digit ("0.00% packet loss", "33 L2 VLANs"), not an
            // address or a plain word, and only up to a capitalised value
            // word, a word with a slash that is no unit, or an all-caps
            // word past the first ("0 CRC" names its number) (#557): past
            // those they are a row's other cells ("1 Up Up Very long
            // description", "192.0.2.0/24 oob UP/UP Static").
            const nameAfter = [];
            // (A unit after any value still names it with the label before:
            // "packets, {{ input_normal_bytes }} bytes", the value maybe "-".)
            if (!numeric && afterAll.length && afterAll.every(w => w && UNIT_WORD.test(w))) nameAfter.push(...afterAll);
            if (numeric || parts[idx].type === 'digit') {
                for (let k = at; k < to; k++) {
                    const w = afterAll[k - at];
                    const raw = (parts[k].lit || '').replace(/^[([]+/, '').replace(/[)\],.:;]+$/, '');
                    // A lower-case value word is skipped ("0 unknown protocol
                    // drops"); a capitalised one is a cell ("Up").
                    if (!w && VALUE_WORDS.has(raw) && raw === raw.toLowerCase()) continue;
                    if (!w || (nameAfter.length > 0 && /^[A-Z][A-Z0-9_-]+$/.test(raw) && !UNIT_WORD.test(raw)) || (/\//.test(raw) && (!UNIT_WORD.test(raw) || raw.split('/').some(x => VALUE_WORDS.has(x.toLowerCase()))))) break;
                    nameAfter.push(w);
                }
            }
            if (numeric && (nextVar || unitVar) && afterAll.length > 0 && (unitVar || (afterAll.length > 1 && INTERVAL_UNIT.test(afterAll[0]))) && before.length === 0 &&
                (!unitVar || parts[idx + 1].interval)) {
                out.set(idx, 'load_interval');
                return;
            }
            // "up 154 days, 19:16": the time up.
            if (parts[idx].span && before.length === 0 && /^up$/i.test(nameWord(parts[idx - 1]) || (parts[idx - 1] && parts[idx - 1].lit) || '')) {
                out.set(idx, 'uptime');
                return;
            }
            const after = clean(nextVar ? (UNIT_WORD.test(afterAll[0] || '') ? [afterAll[0]] : []) : nameAfter).slice(0, SEGMENT_WORDS);
            // A number opening a bracket, before a plural or a unit and
            // more words: the words after name it ("(988 matches)",
            // "(updated 3 seconds ago)"). A unit alone keeps its label
            // ("(max data segment is 1460 bytes)", "RX 12 (3 KB)").
            const bracketed = numeric && after.length > 0 && (/^[([]/.test(parts[idx].prefix || '') || (from < idx && /^[([]/.test(parts[from].lit || ''))) &&
                !after.every(w => UNIT_WORD.test(w)) && (UNIT_WORD.test(after[0]) || /[a-z]s$/i.test(after[0]));
            let words = [];
            if (bracketed) {
                words = after;
            } else if (before.length) {
                // A number takes the one word after it that says what it
                // counts ("MTU 1500 bytes", "Received 0 broadcasts").
                words = before.concat(numeric && after.length === 1 ? after : []);
                label = before;
            } else if (after.length && !ruleAfter(idx, at)) {
                let lead = label;
                // A number in brackets with only a unit after it, and no
                // label before: the words before the bracket name it ("Log
                // Buffer (8192 bytes):" → log_buffer_bytes, #557).
                const opens = /^[([]/.test(parts[idx].prefix || '') || (from < idx && /^[([]/.test(parts[from].lit || ''));
                if (!lead.length && numeric && opens && from > 0) {
                    let k = from;
                    while (k > 0 && seg[k - 1] === seg[from - 1] && parts[k - 1].lit !== undefined) k--;
                    lead = clean(parts.slice(k, from).map(nameWord)).slice(-SEGMENT_WORDS);
                }
                words = after.every(w => UNIT_WORD.test(w)) && lead.length ? lead.concat(after) : after;
            }
            out.set(idx, nameOf(words));
        });
        units.forEach((num, idx) => out.set(idx, out.get(num) ? `${out.get(num)}_unit` : ''));
        return out;
    }

    // A word's brackets and separator glued to it: "(", "ARPA,", "sec)".
    const AFFIX = /^([([]?)(.*?)([)\]]?[,;]?)$/;
    const balanced = w => (w.match(/\(/g) || []).length === (w.match(/\)/g) || []).length && (w.match(/\[/g) || []).length === (w.match(/\]/g) || []).length;

    /**
     * affixOf splits a word into {pre, core, suf}: a bracket glued before
     * it, a bracket and "," or ";" glued after it. A bracket stays in the
     * value when it pairs with one inside it ("9.9(0.0)", "Gi0/1(uplink)").
     */
    function affixOf(text) {
        const m = text.match(AFFIX);
        if (!m[2] || /^[([]?[)\]]?[,;]?$/.test(text)) return { pre: '', suf: '', core: text };
        let [, pre, core, suf] = m;
        if (!balanced(core)) {
            // Give the brackets back, the closing one first.
            const close = suf.match(/^[)\]]/);
            if (close && balanced(core + close[0])) {
                core += close[0];
                suf = suf.slice(1);
            } else if (pre && balanced(pre + core)) {
                core = pre + core;
                pre = '';
            } else {
                core = pre + core + (close ? close[0] : '');
                pre = '';
                if (close) suf = suf.slice(1);
            }
        }
        return { pre, suf, core };
    }

    /**
     * capturePart is the capture of the words toks (one per line, in one
     * place): a date-time or duration (#514) is one value of its pattern;
     * a bracket or separator glued to every word is literal text around
     * the capture ("({{ x }}", "{{ encapsulation }},"); else the words'
     * type. colon: the words are a list's name (NAMED_LIST).
     */
    function capturePart(toks, colon = false) {
        const ws = toks.map(t => {
            if (t.span) return { pre: t.span.pre, suf: t.span.suf, core: t.text.slice(t.span.pre.length, t.text.length - t.span.suf.length), span: t.span };
            return affixOf(t.text);
        });
        // With colon, a list's name (NAMED_LIST): a ":" glued to every
        // word ends it, no part of the value ("ip prefix-list EDGE: 2
        // entries": the name is EDGE, #770 item 4). Elsewhere a ":" stays
        // the value's ("Boot Device: disk0:").
        if (colon && ws.every(w => !w.span && !w.suf && /^[^:\s]*[A-Za-z][^:\s]*:$/.test(w.core))) ws.forEach(w => {
            w.core = w.core.slice(0, -1);
            w.suf = ':';
        });
        const samePre = ws.every(w => w.pre === ws[0].pre);
        const sameSuf = ws.every(w => w.suf === ws[0].suf);
        const pre = samePre ? ws[0].pre : '';
        const suf = sameSuf ? ws[0].suf : '';
        const cores = ws.map(w => (samePre ? '' : w.pre) + w.core + (sameSuf ? '' : w.suf));
        const part = {};
        if (pre) part.prefix = pre;
        if (suf) part.suffix = suf;
        if (!ws.some(w => w.span)) {
            // Unit words that differ ("Kbit/sec", "Kbit"; "5 minute", "30
            // second"): the unit of the number before (counterNames).
            if (cores.every(c => UNIT_WORD.test(c))) {
                part.unit = true;
                if (cores.every(c => INTERVAL_UNIT.test(c))) part.interval = true;
            }
            // A label-less compact duration ("3d04h") is named for its
            // kind, as a span is.
            if (cores.every(c => COMPACT.test(c))) part.spanName = 'duration';
            return Object.assign(part, { type: colType(cores.map(tokType)) });
        }
        let re;
        const res = ws.map((w, k) => (w.span && samePre && sameSuf ? w.span.re : cores[k].split(/ +/).map(x => shapeOf(x) + ',?').join(' +')));
        const n = cores.map(c => c.split(/ +/).length);
        if (ws.every(w => w.span && w.span.kind === 'duration')) re = DURATION_RE;
        else if (res.every(r => r === res[0])) re = res[0];
        else if (n.every(x => x === n[0])) {
            const cols = res.map(r => r.split(' +'));
            re = cols[0].map((c, k) => (cols.every(x => x[k] === c) ? c : '\\S+')).join(' +');
        } else {
            const lo = Math.min(...n);
            const hi = Math.max(...n);
            re = `\\S+(?: +\\S+){${lo - 1},${hi - 1}}`;
        }
        // A label-less date-time or duration is named for its kind.
        const kinds = new Set(ws.map(w => (w.span ? (w.span.kind === 'time' ? 'timestamp' : 'duration') : '')));
        if (kinds.size === 1 && !kinds.has('')) part.spanName = [...kinds][0];
        return Object.assign(part, { type: 're', re, span: true });
    }

    /**
     * optionalTail gives a statement line that extends another line of
     * its group with an optional tail (#557 P3: "{{ a }} input errors, …
     * {{ e }} ignored" and the same line with ", {{ f }} abort" after it,
     * keyed apart by their word counts) the shorter line's names: the
     * values both hold keep one name each (input_errors, never
     * input_errors_2), named from what the shorter line says. The
     * evidence: same group and indent; the shorter line's parts (literal
     * words, a trailing "," aside, and each capture's type, pattern and
     * affixes) are the longer line's first parts, in order; at least two
     * literal words among them; a literal word right after each of its
     * captures; and the longer line goes on after them.
     * Only the shared captures are renamed. When both lines fall in one
     * record, markRepeats still finds the name read twice and gives it a
     * list or a name of its own, so no value is lost in silence; but
     * undoTails first gives the longer line its own names back when both
     * lines fall in one record (a list's rows, "seq 5 deny …" and "seq 10
     * deny … ge 24 le 32" in one prefix list): they are two rows, not
     * one line with an optional tail.
     */
    let tailIds = 0;

    function optionalTail(group, indent, parts) {
        const sig = p => (p.lit !== undefined ? `l:${p.lit.replace(/,$/, '')}` : `c:${p.type || ''}|${p.re || ''}|${p.prefix || ''}|${p.suffix || ''}|${!!p.span}`);
        const mine = parts.map(sig);
        // (Lines that may pair share their indent and first two parts, the
        // shorter line's two literal words at least: one bucket each, so a
        // group of thousands of label lines isn't compared pair by pair,
        // #523's 16,000 label lines.)
        if (mine.length < 2) return;
        const tails = (group.tailLines = group.tailLines || new Map());
        const key = `${indent}\u0000${mine[0]}\u0000${mine[1]}`;
        if (!tails.has(key)) tails.set(key, []);
        const known = tails.get(key);
        for (const o of known) {
            if (o.sig.length === mine.length) continue;
            const [short, long] = o.sig.length < mine.length ? [o.sig, mine] : [mine, o.sig];
            if (short.filter(s => s.startsWith('l:')).length < 2 || !short.every((s, k) => s === long[k])) continue;
            // (Each shared value labelled: a literal word right after
            // every capture of the shorter line, which ends in one. Words
            // caught in a row of captures, "{{ a }} {{ a_2 }} …", name no
            // role.)
            if (!short.every((s, k) => !s.startsWith('c:') || (k + 1 < short.length && short[k + 1].startsWith('l:')))) continue;
            // (The longer line takes the shorter one's names, whichever
            // came first: its shared values are what the shorter line
            // says.)
            const [from, to] = o.sig.length < mine.length ? [o.parts, parts] : [parts, o.parts];
            // (A shorter line's name that is the longer one's with a
            // suffix, "input_errors_2" for "input_errors", only lost the
            // race for the name: the shorter line takes the plain one.)
            const usedIn = ps => new Set(ps.map(p => p.name).filter(Boolean));
            const usedTo = usedIn(to);
            const usedFrom = usedIn(from);
            const id = ++tailIds;
            short.forEach((s, k) => {
                if (!s.startsWith('c:') || to[k].name === from[k].name) return;
                const plain = from[k].name.startsWith(`${to[k].name}_`) && /^\d+$/.test(from[k].name.slice(to[k].name.length + 1));
                const [a, b, used] = plain ? [to, from, usedFrom] : [from, to, usedTo];
                if (used.has(a[k].name)) return;
                used.delete(b[k].name);
                // (undoTails gives it back when both lines fall in one
                // record.)
                b[k].tailOf = b[k].name;
                b[k].tailId = id;
                a[k].tailIds = (a[k].tailIds || []).concat(id);
                b[k].name = b[k].tailName = a[k].name;
                used.add(b[k].name);
            });
            break;
        }
        known.push({ indent, sig: mine, parts });
    }

    /**
     * stmtLines turns a cluster of statement lines (one key) into template
     * lines: words the same in every line stay literal, everything else is
     * captured, and digit-bearing tokens are always captured. A date-time
     * or duration is one word here (valueTokens, #514). Lines whose word
     * counts differ keep their lead literal and capture the rest as one
     * ORPHRASE (anchored by the lead).
     */
    function stmtLines(group, cluster) {
        if (cluster.kv && !cluster.noPairs && cluster.lines.some(l => l.pairs)) return pairLines(group, cluster);
        // Date-times and durations as one word (#514), unless that makes
        // lines of one word count differ ("MON JAN 01 2001 00:00:00" and
        // "MON JAN 01 2001  00:00:00", a clock one or two spaces after).
        const count = f => new Set(cluster.lines.map(l => f(l).length)).size;
        const merged = count(l => l.vtokens || l.tokens) === 1 || count(l => l.tokens) !== 1;
        // A family's start (variantLines, review of #518) is one word here:
        // one value, its whole phrase.
        const famToks = new Map();
        cluster.lines.forEach(l => {
            if (!l.variantStart) return;
            const st = l.tokens.slice(0, l.variantStart);
            famToks.set(l, [{ text: st.map(t => t.text).join(' '), start: st[0].start, end: st[st.length - 1].end, famStart: st }].concat(l.tokens.slice(l.variantStart)));
        });
        const toksOf = l => famToks.get(l) || (merged && l.vtokens) || l.tokens;
        const first = cluster.lines[0];
        const leadLen = cluster.leadLen;
        const leadName = snake(cluster.leadText) || '';
        const counts = new Set(cluster.lines.map(l => toksOf(l).length));
        const out = [];
        const leadParts = toksOf(first).slice(0, leadLen).map(t => ({ lit: t.text }));
        // A label: value line seen once can't tell fixed words from values:
        // its whole value is captured.
        if (cluster.kv && (cluster.lines.length === 1 || cluster.wholeValue) && toksOf(first).length > leadLen) counts.add(-1);
        const anchored = toksOf(first).slice(0, leadLen).some(t => isAnchor(t.text));
        if (counts.size > 1 && leadLen > 0 && anchored) {
            // The words every line shares after its lead word are lead too
            // ("type is" before "Fabric Extender Transceiver" and
            // "10Gbase-SR", #518): words of two letters or more with
            // nothing glued after them (not "e" in "tagged e 1/1 e 1/6",
            // nor "Disabled," in a list), short of the shortest line's last
            // word.
            let lead = leadLen;
            if (!cluster.kv) {
                const min = Math.min(...cluster.lines.map(l => toksOf(l).length));
                const word = t => isAnchor(t.text) && /^[A-Za-z][A-Za-z/-]*[A-Za-z]$/.test(t.text) && !t.span;
                while (lead < min - 1 && word(toksOf(first)[lead]) && cluster.lines.every(l => toksOf(l)[lead].text === toksOf(first)[lead].text)) lead++;
            }
            const leadParts = toksOf(first).slice(0, lead).map(t => ({ lit: t.text }));
            const rest = cluster.lines.map(l => toksOf(l).slice(lead));
            // Gaps of two spaces or more in a value.
            const gaps = r => r.filter((t, k) => k > 0 && t.start - r[k - 1].end > 1).length;
            // Not a value of a statement (no "label:" line, review of
            // #518): a rest with a word glued to "," or ";" before more
            // words (a clause after the value: "up, Dedicated Interface"),
            // or with two gaps of two spaces or more (a header's columns:
            // "Oper       Power   Device"). Such lines are read word by
            // word below.
            // A rest as its text, its gaps kept.
            const restText = r => r.map((t, k) => (k > 0 ? ' '.repeat(Math.max(1, t.start - r[k - 1].end)) : '') + t.text).join('');
            // On any line, label or not, a value never swallows the next
            // "label: value" pair after a gap of two spaces or more ("0
            // lp :  0   sense : PRI", review 2 of #518), nor a word glued to
            // ":" with a value after it ("919638648 Used:  236752096"):
            // such lines are read word by word below.
            const nextLabel = r => LABEL_AFTER_GAP.test(restText(r)) || r.some((t, k) => k > 0 && k < r.length - 1 && /^[A-Za-z][\w()/.-]*:$/.test(t.text));
            const tail = (!cluster.kv && rest.some(r => r.some((t, k) => k < r.length - 1 && /[,;]$/.test(t.text)) || gaps(r) > 1)) || rest.some(nextLabel);
            // The value is named from the whole lead ("Line speed", "admin
            // state is": line_speed, admin_state), not its first word alone
            // (review of #518).
            // (An ACL rule led by its action, "permit tcp any …" beside
            // "permit udp …": the words after it are the rule, #601 item 8.)
            // So is "seq 5 deny 192.0.2.0/24" beside "seq 10 permit …" (a
            // prefix-list's rules under its name's line, #770 item 4): the
            // rule, not a value named seq.
            const seqRule = l => toksOf(l)[0].text === 'seq' && toksOf(l).length > 2 && /^\d+$/.test(toksOf(l)[1].text) && aclLead(toksOf(l).slice(2));
            const capName = !cluster.kv && (aclLead(toksOf(first)) || (lead === 1 && cluster.lines.every(seqRule))) ? 'rule' : lead > leadLen ? snake(toksOf(first).slice(0, lead).map(t => t.text).filter(w => !STOPWORDS.has(w.toLowerCase())).join(' ')) || leadName : leadName;
            // A varying number of words before the same tail holding a
            // "label:" ('"Allow <rule name>; index: 1" {', #601): the words
            // are one value up to the tail (a "," or ";" glued to the end
            // of every one is literal after it), the tail literal but for
            // its values. Read by word count instead, a word of the longest
            // name was literal text and named a field.
            if (tail && !cluster.kv) {
                const min = Math.min(...rest.map(r => r.length));
                const r0 = rest[0];
                const sameAt = k => rest.every(r => {
                    const a = r[r.length - 1 - k].text;
                    const b = r0[r0.length - 1 - k].text;
                    return a === b || (/\d/.test(a) && /\d/.test(b));
                });
                let n = 0;
                while (n < min - 1 && sameAt(n)) n++;
                const mid = r => r.slice(0, r.length - n);
                const labelled = r0.slice(r0.length - n).some(t => /^[A-Za-z][\w()/.-]*:$/.test(t.text));
                if (n >= 2 && labelled && !rest.some(r => nextLabel(mid(r)) || mid(r).some(t => t.span))) {
                    const ends = rest.map(r => mid(r)[mid(r).length - 1].text.slice(-1));
                    const punct = /[,;]/.test(ends[0]) && ends.every(e => e === ends[0]) && mid(r0)[mid(r0).length - 1].text.length > 1 ? ends[0] : '';
                    const value = { name: uniqueName(group, capName), type: 'phrase' };
                    if (punct) value.suffix = punct;
                    const parts = leadParts.concat([value]);
                    for (let k = n; k > 0; k--) {
                        const toks = rest.map(r => r[r.length - k]);
                        const vals = toks.map(t => t.text);
                        if (vals.every(v => v === vals[0]) && !/\d/.test(vals[0]) && !UNSAFE.test(vals[0])) {
                            parts.push({ lit: vals[0] });
                            continue;
                        }
                        const before = parts[parts.length - 1];
                        const want = before.lit !== undefined && /:$/.test(before.lit) ? snake(before.lit.slice(0, -1)) : '';
                        parts.push(Object.assign({ name: uniqueName(group, want || `${capName}_${n - k + 1}`) }, capturePart(toks)));
                    }
                    out.push({ indent: first.indent, parts, from: cluster, src: cluster.lines });
                    return out;
                }
            }
            // A number and its unit on some lines, a word on the others
            // ("Line speed 1000000 kbps", "Line speed unknown"): two lines,
            // the number still a number. (Not a label: value line, whose
            // lines a group may start on.)
            const longer = rest.filter(r => r.length > 1);
            const unitOf = r => r.slice(1).map(t => t.text).join(' ');
            const unitTail = !cluster.kv && !tail && longer.length > 0 && longer.length < rest.length &&
                rest.every(r => r.length === 1 ? !/\d/.test(r[0].text) : r.length === longer[0].length && /^\d+$/.test(r[0].text) && unitOf(r) === unitOf(longer[0]) && r.slice(1).every(t => isAnchor(t.text) && !/\d/.test(t.text)));
            if (unitTail) {
                const unit = snake(unitOf(longer[0]));
                const num = Object.assign({ name: uniqueName(group, capName && unit ? `${capName}_${unit}` : capName) }, capturePart(longer.map(r => r[0])));
                out.push({ indent: first.indent, parts: leadParts.concat([num], longer[0].slice(1).map(t => ({ lit: t.text }))), from: cluster, src: cluster.lines.filter((l, k) => rest[k].length > 1) });
                const words = rest.filter(r => r.length === 1).map(r => r[0]);
                out.push({ indent: first.indent, parts: leadParts.concat([Object.assign({ name: uniqueName(group, capName) }, capturePart(words))]), from: cluster, src: cluster.lines.filter((l, k) => rest[k].length === 1) });
                return out;
            }
            // Values on some lines, words with no digit on the others
            // ("192.0.2.1 to network 0.0.0.0" and "not set" after
            // "Gateway of last resort is", #605): a line for each, the
            // values typed and named (the first from the lead), the words
            // one capture of words with no digit under the first value's
            // name, so neither line matches the other's and no value holds
            // two. (Values of one word count only.)
            // (Led by an address or a number: "v4 example.com" is a name,
            // "set (10 sec)" a state, #605 review.)
            const numeric = t => /^(?:ip|prefix|int|sint|float)$/.test(tokType(affixOf(t.text).core));
            const valued = rest.filter(r => r.some(t => /\d/.test(t.text)));
            const leadsValue = valued.every(r => numeric(r[0]));
            if (!cluster.kv && !tail && leadsValue && valued.length > 0 && valued.length < rest.length && rest.every(r => r.length > 0) &&
                valued.every(r => r.length === valued[0].length && r.length > 1) && !rest.some(r => r.some(t => UNSAFE.test(t.text)))) {
                const parts = leadParts.slice();
                let firstName = '';
                for (let j = 0; j < valued[0].length; j++) {
                    const toks = valued.map(r => r[j]);
                    if (!toks.some(t => /\d/.test(t.text)) && toks.every(t => t.text === toks[0].text) && j > 0) {
                        parts.push({ lit: toks[0].text });
                        continue;
                    }
                    const before = snake(nameWord(parts[parts.length - 1]));
                    const part = Object.assign(capturePart(toks), { name: uniqueName(group, j === 0 || !before || STOPWORDS.has(before) ? capName || 'value' : before) });
                    if (!firstName) firstName = part.name;
                    parts.push(part);
                }
                const lines = cluster.lines.filter((l, k) => valued.includes(rest[k]));
                // (Each word with a letter: a name with a digit, "PL_10",
                // is a word here, and no address or number is.)
                const words = { name: firstName, type: 'cell', letters: true };
                // The lines of a list group of their own: each starts a
                // record, or one with no line of the other before it is lost.
                if (group.list && group.lines.length === 0) parts.find(isVar).start = words.start = true;
                out.push({ indent: first.indent, parts, from: cluster, src: lines });
                out.push({ indent: first.indent, parts: leadParts.concat([words]), from: cluster, src: cluster.lines.filter(l => !lines.includes(l)) });
                return out;
            }
            if (!tail && rest.every(r => r.length > 0)) {
                const multi = rest.some(r => r.length > 1);
                // A value with two spaces inside ("AU  - Australia") is no
                // phrase: the rest of the line, whatever its spaces.
                // (Not a legend of entries two spaces apart, "S-Static
                // D-Dynamic" or "1 = 802.1x …;  1+ = …", review 2 of #518:
                // its words are no value, so the line can't be one.)
                const wide = rest.some(r => gaps(r) > 0) && !rest.some(r => legendLike(restText(r)));
                const cap = wide ? { type: 're', re: TEXT_RE, rest: true } : multi ? { type: 'phrase' } : capturePart(rest.map(r => r[0]));
                out.push({ indent: first.indent, parts: leadParts.concat([Object.assign({ name: uniqueName(group, capName) }, cap)]), from: cluster, src: cluster.lines });
                return out;
            }
            // Some lines have nothing after the lead: split by count.
        }
        const byCount = new Map();
        cluster.lines.forEach(l => {
            const k = toksOf(l).length;
            if (!byCount.has(k)) byCount.set(k, []);
            byCount.get(k).push(l);
        });
        // Two sentences behind one lead word ("BGP table version is 9, main
        // routing table version 9" and "BGP activity 24/0 prefixes, 25/0
        // paths, scan interval 60 secs", review 2 of #518): lines of one
        // length whose words differ, both with no digit, in three places or
        // more and in half the line's places, are two lines. (A status word
        // or two differ in one line's values.)
        if (!cluster.lines.some(l => l.variantKey)) {
            [...byCount.entries()].forEach(([k, ls]) => {
                const wording = l => toksOf(l).map(t => (/\d/.test(t.text) ? '#' : t.text));
                const ws = [...new Set(ls.map(l => wording(l).join(' ')))].map(w => w.split(' '));
                if (ws.length < 2) return;
                const apart = (a, b) => {
                    const d = a.filter((w, i) => w !== b[i] && w !== '#' && b[i] !== '#').length;
                    return d >= 3 && d * 2 >= a.length;
                };
                // Wordings not apart from each other are one line.
                const root = ws.map((w, i) => i);
                const find = i => (root[i] === i ? i : (root[i] = find(root[i])));
                ws.forEach((a, i) => ws.forEach((b, j) => {
                    if (j > i && !apart(a, b)) root[find(j)] = find(i);
                }));
                if (new Set(ws.map((w, i) => find(i))).size < 2) return;
                byCount.delete(k);
                ls.forEach(l => {
                    const key = `${k}|${find(ws.findIndex(w => w.join(' ') === wording(l).join(' ')))}`;
                    if (!byCount.has(key)) byCount.set(key, []);
                    byCount.get(key).push(l);
                });
            });
        }
        // A word between two values on some lines ("<a> to <b>") where the
        // others of that length have a value (a list "<a>, <b>, <c>,"): two
        // lines, the word literal on its own (#601), never captured as a
        // value.
        [...byCount.entries()].forEach(([k, ls]) => {
            if (ls.length < 3 || ls.some(l => l.variantKey)) return;
            const n = toksOf(ls[0]).length;
            const digit = t => !!t && /\d/.test(t.text);
            for (let p = 1; p < n - 1; p++) {
                const w = ls.map(l => toksOf(l)[p].text);
                const word = w.find(x => !/\d/.test(x));
                if (!word || !isAnchor(word) || UNSAFE.test(word)) continue;
                const withWord = ls.filter((l, i) => w[i] === word && digit(toksOf(l)[p - 1]) && digit(toksOf(l)[p + 1]));
                const others = ls.filter((l, i) => w[i] !== word);
                // (The others are a list: a "," ends the word before; "<a>
                // via <b>" beside "<a> <b> via" is one line's values.)
                const listed = l => /,$/.test(toksOf(l)[p - 1].text);
                if (withWord.length < 2 || others.length === 0 || withWord.length + others.length !== ls.length || !others.every(l => digit(toksOf(l)[p]) && listed(l)) || withWord.some(listed)) continue;
                byCount.delete(k);
                byCount.set(`${k}|${word}`, withWord);
                byCount.set(`${k}|#${p}`, others);
                return;
            }
        });
        // Lines of one key with different word counts are alternatives: a
        // value in the same role keeps the same name in each.
        const shared = new Map();
        // In a family of lines that differ in their first word
        // (variantLines, #518), a word is literal only when every line of
        // the family has it: "Full-duplex," on the one line of its length
        // is a value, as it is on the others.
        const variant = cluster.lines.some(l => l.variantKey);
        const everywhere = w => !variant || cluster.lines.every(l => toksOf(l).some(t => t.text === w));
        byCount.forEach(ls => {
            const inLine = new Set();
            const n = toksOf(ls[0]).length;
            const parts = [];
            for (let p = 0; p < n; p++) {
                const toks = ls.map(l => toksOf(l)[p]);
                const vals = toks.map(t => t.text);
                const constant = vals.every(v => v === vals[0]);
                if (p === 0 && toks.every(t => t.famStart)) {
                    // The family's start: one value, a phrase when any line's
                    // has two words or more, its "," literal after it.
                    const all = cluster.lines.map(l => famToks.get(l)[0].famStart);
                    if (all.every(st => st.length === 1)) parts.push(capturePart(toks.map(t => t.famStart[0])));
                    else if (all.every(st => st.length === all[0].length && st.every(w => /,$/.test(w.text)))) {
                        // Words each ending in "," ("Full-duplex, 100Mb/s,",
                        // "Auto-duplex, Auto-speed,"): a value each, split at
                        // the commas (review 2 of #518). One after the first
                        // is named from what its words end in after a "-"
                        // (speed).
                        all[0].forEach((w0, k) => {
                            const part = capturePart(toks.map(t => Object.assign({}, t.famStart[k], { text: t.famStart[k].text.slice(0, -1) })));
                            part.suffix = (part.suffix || '') + ',';
                            if (k > 0) {
                                const tails = [...new Set(all.map(st => (st[k].text.match(/^[A-Za-z]+-([A-Za-z]{3,}),$/) || [])[1]).filter(Boolean).map(x => x.toLowerCase()))];
                                part.familyName = tails.length === 1 ? snake(tails[0]) : `${ls[0].variantName}_${k + 1}`;
                            }
                            parts.push(part);
                        });
                    } else {
                        const comma = all.every(st => /,$/.test(st[st.length - 1].text));
                        parts.push(Object.assign({ type: 'phrase', family: true }, comma ? { suffix: ',' } : {}));
                    }
                    continue;
                }
                // (So is a protocol's name with a digit, "IPv6", the same in
                // two lines or more: "IPv6 access list EDGE" is no value
                // named "access", #770 item 4. Gate 1 takes a fixed word
                // with a letter matched on two lines as literal text.)
                // (Only beside a value of the line: "IPv6" alone on its
                // line, a package's name, stays a value.)
                // Only as the line's first word before words of a list's
                // kind ("IPv6 access list", "IPv4 prefix-list"): elsewhere
                // "IPv4 Unicast" or "ipv4" may be the value a field holds.
                const varies = q => ls.some(l => toksOf(l)[q].text !== toksOf(ls[0])[q].text);
                const listed = q => NAMED_LIST.test(toksOf(ls[0]).slice(0, q + 1).map(t => t.text).join(' ') + ' x');
                const family = p === 0 && constant && ls.length >= 2 && FAMILY_WORD.test(vals[0]) && n > 2 && !varies(1) && (listed(1) || listed(2)) && toksOf(ls[0]).some((t, q) => q > 0 && varies(q));
                if (p < leadLen || (constant && (!/\d/.test(vals[0]) || family) && !UNSAFE.test(vals[0]) && !toks[0].span && everywhere(vals[0]) && !ls.every(l => l.cellRow))) {
                    parts.push({ lit: vals[0] });
                } else {
                    // (A list's name, its words before it literal: "ip
                    // prefix-list {{ name }}:".)
                    const named = p > 0 && parts.every(q => q.lit !== undefined) && NAMED_LIST.test(parts.map(q => q.lit).concat('x').join(' '));
                    parts.push(capturePart(toks, named));
                }
            }
            if (!parts.some(p => p.lit === undefined)) {
                // Nothing varies: capture what follows the lead, and the
                // words after it that every line of the cluster has in their
                // place (review of #518: "Line speed unknown" beside "Line
                // speed 1000000 kbps" is "Line speed {{ line_speed }}").
                let from = Math.max(leadLen, 1);
                if (from >= n) return; // a lone word: leave it to the void group
                // A section's start that ends in a word glued to ":" is the
                // label of the lines under it ("Inventory Management:",
                // review 2 of #518), no value: sectionGroup marks it.
                if (cluster.sectionStart && from === n - 1 && ls.every(l => /^[A-Za-z][\w/-]*:$/.test(toksOf(l)[from].text))) return;
                const lead0 = from;
                // (Not over a header's columns, two spaces apart.)
                const spaced = ls.some(l => toksOf(l).some((t, k) => k > 0 && t.start - toksOf(l)[k - 1].end > 1));
                if (!cluster.kv && !spaced && cluster.lines.length > ls.length) {
                    const word = t => t && isAnchor(t.text) && /^[A-Za-z][A-Za-z/-]*[A-Za-z]$/.test(t.text) && !t.span;
                    while (from < n - 1 && word(toksOf(ls[0])[from]) && cluster.lines.every(l => toksOf(l)[from] && toksOf(l)[from].text === toksOf(ls[0])[from].text)) from++;
                }
                const labelName = from > lead0 ? snake(parts.slice(0, from).map(q => q.lit).filter(w => !STOPWORDS.has(w.toLowerCase())).join(' ')) : '';
                // A clause after a "," is no part of the value ("admin state
                // is up, Dedicated Interface", review of #518): the value
                // ends at the ",", the clause stays literal.
                let clause = [];
                if (!cluster.kv) {
                    const c = parts.findIndex((q, k) => k >= from && k < n - 1 && /[,;]$/.test(q.lit));
                    if (c >= 0) clause = parts.splice(c + 1);
                }
                const rest = parts.splice(from);
                if (rest.length > 1 && !parts.some(q => isAnchor(q.lit))) {
                    // No word to anchor a phrase: capture each word.
                    rest.forEach((q, k) => parts.push(capturePart(ls.map(l => toksOf(l)[from + k]))));
                } else if (rest.length > 1) {
                    parts.push({ type: 'phrase' });
                } else {
                    parts.push(capturePart(ls.map(l => toksOf(l)[from])));
                }
                if (labelName) parts[parts.length - 1].labelName = labelName;
                if (clause.length) {
                    const v = parts[parts.length - 1];
                    if (v.type === 'phrase' && /[,;]$/.test(rest[rest.length - 1].lit)) v.suffix = rest[rest.length - 1].lit.slice(-1);
                    parts.push(...clause);
                }
            }
            // Names: from the value's own segment of the sentence
            // (counterNames, #516), prefixed with the label of a label:
            // value line; else the nearest literal word before; else the
            // lead.
            // A first word that is a value (markValueLeads, #601.9) names
            // nothing: "edge-b uptime is {{ uptime }}".
            const valueLead = ls.every(l => l.valueLead);
            if (valueLead && parts[0] && parts[0].lit !== undefined) parts[0] = Object.assign({}, parts[0], { noName: true });
            // An ACL rule's words name none of its values (#601 item 8).
            const acl = aclRule(parts);
            if (acl) acl.words.forEach(k => (parts[k] = Object.assign({}, parts[k], { noName: true })));
            // Nor does a list's name, the word after its keyword ("ip
            // prefix-list EDGE: 2 entries": entries, never
            // ip_prefix_list_edge_entries, #770 item 4).
            parts.forEach((q, k) => {
                if (k > 0 && q.lit !== undefined && parts.slice(0, k).every(x => x.lit !== undefined) && NAMED_LIST.test(parts.slice(0, k + 1).map(x => x.lit).join(' ').replace(/:$/, ''))) parts[k] = Object.assign({}, q, { noName: true });
            });
            const named = counterNames(parts, { seq: ls.every(l => l.seqNo) });
            let firstVar = true;
            let varNo = 0;
            parts.forEach((p, idx) => {
                if (p.lit !== undefined) return;
                let want = named.get(idx) || '';
                if (acl && idx === acl.seq) want = 'sequence';
                if (idx === 0 && ls[0].variantName) want = ls[0].variantName;
                if (idx === 0 && valueLead) want = 'name';
                if (p.familyName) want = p.familyName;
                if (!want && p.labelName && !acl) want = p.labelName;
                // (An ACL rule's words after its action, as one phrase: the rule.)
                if (!want && acl && p.type === 'phrase') want = 'rule';
                // (A value after another "label:" on the line, "storage-type:
                // nonvolatile active access-list: 10", is that label's,
                // review 2 of #518.)
                const ownLabel = cluster.kv && parts.slice(leadLen, idx).some(q => q.lit !== undefined && /:$/.test(q.lit));
                if (ownLabel) {
                    const q = parts.slice(leadLen, idx).reverse().find(x => x.lit !== undefined && /:$/.test(x.lit));
                    const lw = snake(q.lit.slice(0, -1));
                    if (lw && !want.endsWith(lw)) want = lw;
                }
                if (cluster.kv) {
                    if ((firstVar && !ownLabel) || !want) want = leadName || want;
                    else if (leadName && !want.startsWith(leadName)) want = `${leadName}_${want}`;
                }
                firstVar = false;
                let fallback = false;
                if (!want) {
                    fallback = true;
                    let prev = '';
                    for (let b = idx - 1; b >= 0; b--) {
                        // (In an ACL rule, no word at or before the action
                        // names a value after it: "extended deny {{ … }}".)
                        if (acl && idx > acl.at && b <= acl.at) break;
                        // Not past another value: "from {{ a }} to {{ b }}"
                        // names b from "to", never "from" (review 2 of
                        // #518).
                        // (A value right before it is skipped: "Feb {{ a }}
                        // {{ b }}".)
                        if (parts[b].lit === undefined) {
                            // (In an ACL rule, a word before another value
                            // is that value's: "seq {{ seq }} deny {{ prefix }}".)
                            if (acl) break;
                            if (b === idx - 1) continue;
                            const w = snake(nameWord(parts[idx - 1]));
                            if (parts[idx - 1].lit !== undefined && /^[a-z]{2,}$/.test(w)) {
                                prev = w;
                                break;
                            }
                            continue;
                        }
                        const w = snake(nameWord(parts[b]));
                        if (w && !STOPWORDS.has(w) && w.length > 1) {
                            prev = w;
                            break;
                        }
                    }
                    const next = snake(nameWord(parts[idx + 1]));
                    // A prefix with no word to name it is named for its type
                    // ("{{ prefix | PREFIX }} is variably subnetted", #557).
                    want = prev || (VALUE_WORDS.has(leadName) || (acl && (acl.lead.has(leadName) || idx > acl.at)) ? '' : leadName) || (next && !STOPWORDS.has(next) && !acl ? next : '') || cluster.fallbackName || p.spanName || (p.type === 'prefix' ? 'prefix' : '') || 'value';
                }
                // (Lines of one value-led family, markValueLeads: one line
                // in each sample, so one name for each of their values,
                // counted after the lead, captured or not.)
                const famKey = valueLead ? `${ls[0].valueLeadKey}|${idx === 0 ? 'lead' : varNo++}` : null;
                const famNames = famKey && (group.valueLeadNames = group.valueLeadNames || new Map());
                if (famKey && famNames.has(famKey) && !inLine.has(famNames.get(famKey))) {
                    p.name = famNames.get(famKey);
                } else if (acl && (idx === acl.seq || fallback)) {
                    // (Each rule's number its own, and each value named
                    // for want of a word: rules of one key fall in one
                    // record, #601 item 8.)
                    p.name = uniqueName(group, want);
                } else if (shared.has(want) && !inLine.has(shared.get(want))) {
                    p.name = shared.get(want);
                } else {
                    p.name = uniqueName(group, want);
                    if (!shared.has(want)) shared.set(want, p.name);
                }
                if (famKey && !famNames.has(famKey)) famNames.set(famKey, p.name);
                inLine.add(p.name);
            });
            optionalTail(group, ls[0].indent, parts);
            // Lines of two lengths that read alike ("server {{ server |
            // ORPHRASE }}" twice, review 2 of #518) are one line: the
            // second would never match.
            const same = out.find(o => o.from === cluster && o.indent === ls[0].indent && JSON.stringify(o.parts) === JSON.stringify(parts));
            if (same) same.src = same.src.concat(ls);
            else out.push({ indent: ls[0].indent, parts, from: cluster, src: ls });
        });
        return out;
    }

    /**
     * pairLines turns a cluster of "label: value" lines, some holding
     * several pairs or a quoted value (#517), into template lines: one per
     * form (its labels, colons, quotes and separators), each pair's label
     * literal and its value captured, named from the label. A label is one
     * field in every form ("row status: x" with or without "access-list:
     * y"). A value:
     * - quoted: captured between its quotes, spaces and all, or empty;
     * - one word in each occurrence: its type (optional when one is empty);
     * - words, last on the line in every form: the rest of the line;
     * - words before another pair: single-spaced words (with no "," or ";"
     *   when pairs are separated by them), so two spaces or a separator end
     *   it.
     * A separator glued to a value is glued to its capture; one after a
     * space is literal text. A line pairsOf can't read is built as before.
     */
    function pairLines(group, cluster) {
        const parsed = cluster.lines.map(L => ({ L, ps: L.pairs || pairsOf(L.raw) }));
        const ok = parsed.filter(x => x.ps);
        const out = [];
        const byLabel = new Map(); // label → [{p, last}]
        ok.forEach(({ ps }) => ps.forEach((p, k) => {
            if (!byLabel.has(p.label)) byLabel.set(p.label, []);
            byLabel.get(p.label).push({ p, last: k === ps.length - 1 });
        }));
        const commas = ok.some(({ ps }) => ps.some(p => p.sep));
        // A label's field names, made on first use (a value of numbers with
        // units has several). A label that comes again on one line is
        // another field: "<name>_2" ("Port: Gi1, Speed: 1000, Port: Gi2").
        const names = new Map();
        const namesOf = (p, sp, occ) => {
            const key = `${p.label}#${occ}`;
            if (!names.has(key)) {
                const base = (snake(p.label) || 'value') + (occ > 0 ? `_${occ + 1}` : '');
                names.set(key, sp.multi ? specNames(group, base, sp.multi) : [uniqueName(group, base)]);
            }
            return names.get(key);
        };
        // A label's capture type is the same in every form; whether it may
        // be empty is the form's own (an empty value in one form must not
        // let another form's line read that line too).
        const specs = new Map();
        const spec = (p, opt, lastHere) => {
            const key = `${p.label}|${p.quoted}`;
            if (!specs.has(key)) {
                const os = byLabel.get(p.label).filter(o => o.p.quoted === p.quoted);
                const full = os.map(o => o.p.value).filter(v => v !== '');
                let sp;
                // Numbers with units or between the same words, never empty,
                // are typed fields as in padded records (#509): "86400
                // Seconds", "4.34 / 4.39".
                const multi = !p.quoted && full.length === os.length && full.some(v => /\s/.test(v)) ? valueSpec(full.map(v => ({ value: v, raw: ' ' + v })), false) : null;
                if (p.quoted) sp = { type: 'quoted' };
                else if (multi && (multi.kind === 'split' || multi.kind === 'units')) sp = { multi };
                else if (full.length === 0) sp = { type: 'word' };
                else if (full.every(v => !/\s/.test(v))) sp = { type: colType(full.map(tokType)) };
                else sp = { type: commas ? 'pcell' : 'cell', words: true };
                specs.set(key, sp);
            }
            const sp = Object.assign({}, specs.get(key));
            // Words last on the line are the rest of it (another form's
            // lines it would read are checked below).
            if (sp.words && lastHere) Object.assign(sp, { type: 're', re: TEXT_RE, rest: true });
            delete sp.words;
            if (opt && sp.type !== 'quoted' && !sp.multi) {
                sp.opt = true;
                if (sp.rest) sp.re = OPT_TEXT_RE;
            }
            return sp;
        };
        const forms = new Map();
        ok.forEach(({ L, ps }) => {
            const key = L.indent + '|' + ps.map(pairForm).join('/');
            if (!forms.has(key)) forms.set(key, { ps, src: [], pss: [] });
            forms.get(key).src.push(L);
            forms.get(key).pss.push(ps);
        });
        const lines = [];
        forms.forEach(f => {
            const parts = [];
            const occs = new Map();
            f.ps.forEach((p, k) => {
                const occ = occs.get(p.label) || 0;
                occs.set(p.label, occ + 1);
                const words = p.label.split(' ');
                let pre = p.quoted ? '"' : '';
                if (p.glued) {
                    // The colon glued to the value, and the label's last
                    // word glued to the colon.
                    pre = (p.spaceColon ? '' : words.pop()) + ':' + pre;
                }
                words.forEach(w => parts.push({ lit: w }));
                if (!p.glued) {
                    if (p.spaceColon) parts.push({ lit: ':' });
                    else parts[parts.length - 1].lit += ':';
                }
                // A last label with no value in any line of the form ends
                // the line ("VRF Name:"): no capture, which would want a
                // space after the colon. A quoted one keeps its quotes ('""').
                if (k === f.ps.length - 1 && !p.quoted && f.pss.every(ps => ps[k].value === '')) return;
                const sp = spec(p, f.pss.some(ps => ps[k].value === ''), k === f.ps.length - 1);
                const suf = (p.quoted ? '"' : '') + (p.sep && !p.spaceSep ? p.sep : '');
                if (sp.multi) {
                    const vs = specParts(sp.multi, namesOf(p, sp, occ), pre || undefined);
                    const lastPart = vs[vs.length - 1];
                    if (suf && lastPart.lit !== undefined) lastPart.lit += suf;
                    else if (suf) lastPart.suffix = suf;
                    parts.push(...vs);
                } else {
                    const v = Object.assign({ name: namesOf(p, sp, occ)[0] }, sp);
                    if (pre) v.prefix = pre;
                    if (suf) v.suffix = suf;
                    parts.push(v);
                }
                if (p.sep && p.spaceSep) parts.push({ lit: p.sep });
            });
            lines.push({ indent: f.src[0].indent, parts, from: cluster, src: f.src });
        });
        // A rest-of-line value that would read another form's line (one
        // with more pairs after it) is single-spaced words instead.
        if (!(budget && budget.out)) {
            lines.forEach(tl => {
                const v = tl.parts[tl.parts.length - 1];
                if (!v.rest || v.type !== 're') return;
                if (!lines.some(o => o !== tl && o.src.some(L => simMatch(tl, L.raw)))) return;
                delete v.rest;
                delete v.re;
                v.type = commas ? 'pcell' : 'cell';
            });
        }
        // A form whose every line another form's line reads (an empty value
        // before " ," or ",") is that form: two lines of a group must not
        // read one line. The form with the most lines is kept first.
        const sim = !(budget && budget.out);
        lines.sort((a, b) => b.src.length - a.src.length).forEach(tl => {
            const into = sim && out.find(o => tl.src.every(L => simMatch(o, L.raw)));
            if (into) into.src = into.src.concat(tl.src);
            else out.push(tl);
        });
        const other = parsed.filter(x => !x.ps).map(x => x.L);
        if (other.length) out.push(...stmtLines(group, Object.assign({}, cluster, { lines: other, noPairs: true })));
        return out;
    }

    /** clusterKey groups statement lines that one template line should match. */
    function stmtKey(L) {
        // A row of a run led by a value, though its first word has no digit
        // (promoteText, #518): one line with the run's row.
        if (L.rowOf) return stmtKey(keyLine(L));
        // One of a family of lines that differ in their first word
        // (variantLines, #518): no lead word.
        if (L.variantKey) return { key: L.variantKey, leadLen: 0, leadText: '' };
        if (L.kv) {
            const leadTokens = (L.vtokens || tokensOf(L.raw)).findIndex(t => t.text.includes(L.kv.sep));
            const leadLen = leadTokens + 1;
            return { key: `kv|${L.indent}|${L.kv.label}|${L.kv.sep}`, leadLen, leadText: L.kv.label, kv: true };
        }
        // A date-time or duration is one word (#514): a line led by one
        // ("Tue May 10 …") is keyed by its type, not by its weekday.
        const toks = L.vtokens || L.tokens;
        const t0 = toks[0].text;
        if (!toks[0].span && !/\d/.test(t0) && !UNSAFE.test(t0) && !L.cellRow) {
            return { key: `w|${L.indent}|${t0}`, leadLen: 1, leadText: t0.replace(/[,.:;]$/, '') };
        }
        // Led by a date-time: "v|", a heading line as a word is (stmtGroups).
        return { key: `${toks[0].span ? 'v' : 't'}|${L.indent}|${toks.map(t => (t.span ? t.span.kind : tokType(t.text))).join(',')}`, leadLen: 0, leadText: '' };
    }

    /** keyLine is the row L is keyed as (L.rowOf, followed), or L. */
    function keyLine(L) {
        while (L.rowOf) L = L.rowOf;
        return L;
    }

    function addCluster(clusters, L, order) {
        const k = stmtKey(L);
        if (!clusters.has(k.key)) {
            clusters.set(k.key, Object.assign(k, { lines: [], order: order.n++ }));
        }
        clusters.get(k.key).lines.push(L);
        return k.key;
    }

    /**
     * markValueLeads marks lines led by a word that is a value, not a label
     * (#601.9: "my_device uptime is 1 week, 2 days" and "edge-b uptime is
     * 3 days": the host name leads the line). Evidence: lines at one
     * indent that read the same after their first word (words with a digit
     * as "#", a date-time or duration as its kind), starting with a
     * lower-case word, in two samples or more, once in each, whose first
     * words differ, two or more of them with no digit, each in one sample
     * only and shaped as a device name (a "-" or "_" inside it: "edge-b",
     * "my_device"). Such a line gets L.valueLead when its first word has
     * a name's shape ("-", "_" or a digit) and is in one sample only, or
     * holds a digit; a first word seen in two samples or more stays a
     * label ("System uptime is …" beside host names), and so does a plain
     * word ("Input rate is …", "Output rate is …": qualifiers, review of
     * #695; "gemini uptime is …" too, for want of evidence). The words stay literal text, as before; only names change
     * (stmtLines): the lead names no value, and a captured lead is "name".
     */
    function markValueLeads(all) {
        const fams = new Map(); // indent and the words after the first → [{si, L}]
        all.forEach((lines, si) => lines.forEach(L => {
            if (L.kind !== 'data' || L.kv || L.pkv || L.eq || L.legend || L.variantKey || L.rowOf || L.seqNo) return;
            const toks = L.vtokens || L.tokens;
            if (toks.length < 3 || toks[0].span || /[:=]$/.test(toks[0].text) || UNSAFE.test(toks[0].text)) return;
            const rest = toks.slice(1);
            // (The line goes on as a sentence about its first word: a
            // lower-case word after it, "uptime is …", not "(Master) 1 :"
            // or a MAC.)
            if (!/^[a-z][a-z-]*[a-z]$/.test(rest[0].text) || rest[0].span || !rest.some(t => !t.span && isAnchor(t.text))) return;
            const k = `${L.indent}|${rest.map(t => (t.span ? `#${t.span.kind}` : /\d/.test(t.text) ? '#' : t.text)).join(' ')}`;
            if (!fams.has(k)) fams.set(k, []);
            fams.get(k).push({ si, L });
            L.valueLeadKey = k;
        }));
        fams.forEach(list => {
            const bySample = new Map();
            list.forEach(({ si, L }) => bySample.set(si, (bySample.get(si) || []).concat([L])));
            if (bySample.size < 2 || [...bySample.values()].some(ls => ls.length !== 1)) return;
            const lead = L => (L.vtokens || L.tokens)[0].text;
            const samplesOf = new Map();
            list.forEach(({ L }) => samplesOf.set(lead(L), (samplesOf.get(lead(L)) || 0) + 1));
            // A device name's shape (review of #695): a "-" or "_" inside
            // it, or a digit ("edge-b", "my_device", "rtr1"). A qualifier
            // ("Input rate is 5 pps", "Output rate is 3 pps") is a plain
            // word: a label in each sample.
            const named = w => /\w[-_]\w|\d/.test(w);
            const value = L => named(lead(L)) && (samplesOf.get(lead(L)) === 1 || /\d/.test(lead(L)));
            // (Two or more first words with no digit, each in one sample and
            // of a name's shape: counts, "12 bytes total" and "40 bytes
            // total", are no names.)
            if (list.filter(({ L }) => samplesOf.get(lead(L)) === 1 && !/\d/.test(lead(L)) && named(lead(L))).length < 2) return;
            list.forEach(({ L }) => {
                if (value(L)) L.valueLead = true;
            });
        });
    }

    // A sample line → its sample's lines (recordLines: what stands
    // between two lines of a record).
    const sampleLines = new WeakMap();
    // A sample's lines → every sample's lines of the build (tabIndented).
    const sampleSets = new WeakMap();
    // The tab reading of the build under way (heuristicTemplate): on, the
    // keys of the lines whose tabs were set to their stops, of the lines
    // of the tables read tabIndented, and of the lines of the tables read
    // under a header.
    let tabReading = null;
    // (The #966 empty-first-cell reading for the input being built: on,
    // and whether it placed a row (hit) or left a line that looks like
    // one unplaced (miss); see heuristicTemplate.)
    let leadReading = null;
    // (Once the rule has placed a row and a line it can't place is seen,
    // the input is built with it off whatever comes after: the build stops
    // there, LeadOff, and is made again with it off, #1038 review r1038a
    // S1.)
    class LeadOff extends Error {
        constructor(reading) {
            super('lead reading off');
            this.reading = reading;
        }
    }
    function leadMiss() {
        if (!leadReading) return;
        leadReading.miss = true;
        if (leadReading.hit) throw new LeadOff(leadReading);
    }
    // The build under way (buildHeuristic) holds a lone key=value line
    // with no digit, a line of one pair no key=value table joined, or a
    // kvOff (#984): a sample holds a row of one pair that joins no table,
    // a lone key=value line, or a value a pair split leaves holding "=",
    // or (kvForce) a join changed the reading of a row it did not touch,
    // or (!kvOn) the readings are not asked for. Its key=value
    // rows are read as on generate-core/60 (no row of one pair joins, no
    // header is refused, eqHeaderless, and a line of rows with no digit
    // is not kept, keyAnchored): on 60 such inputs were often loud only
    // by a double-match the new readings would remove, leaving them
    // silent; and a lone line is not a table (lead, 2026-12-17).
    let kvOff = false;
    // kvForce: the build is made again with kvOff (heuristicOnce), as a
    // join changed the reading of rows it did not touch (eqGroup sets
    // kvClash).
    let kvForce = false;
    let kvClash = false;
    // kvHeads: per header line (its words), whether the key=value rows
    // under it refused it (eqHeaderless), for the build under way.
    let kvHeads = new Map();
    // kvCounts (review r985i): per key of a line joining
    // one-pair rows, the word counts before the key its rows hold, across
    // every line and group of the build.
    let kvCounts = new Map();
    // kvOpen / kvJoin (review r985j): a line of multi-pair rows with open
    // flags, and a join of one-pair rows, anywhere in the build.
    let kvOpen = false, kvJoin = false;
    // kvVoided (review r985k M2): the key=value rows (sample, line) a build
    // leaves to the void group, while heuristicOnce tracks them.
    let kvVoided = null;
    // kvOn: the #984 readings may be used at all. Only heuristicCandidate
    // sets it, as it can run gate 1 on generate-core/60's template first
    // and keep 60's where that fails; heuristicTemplate alone can't tell,
    // so it reads as 60 (#984 review r985c M1).
    let kvOn = false;
    let lastTabReading = 'off';
    const lineKey = L => `${L.sample}\u0000${L.index}`;
    const lineOfKey = (lines, k) => {
        const [name, i] = k.split('\u0000');
        return (lines.get(name) || [])[Number(i)] || '';
    };

    /**
     * build turns the structure of every sample into the template. ctx
     * collects the void lines (one void group at the top).
     */
    function buildHeuristic(samples) {
        const ctx = { voids: new Map(), voidLines: [], groupNames: new Set(), doubts: [], audits: [], wholes: [], ruled: [] };
        const reading = tabReading && tabReading.on ? tabReading : null;
        if (reading) {
            reading.set = new Set();
            reading.read = new Set();
            reading.headed = new Set();
        }
        const all = samples.map(s => {
            const raws = splitLines(s.text);
            if (!reading) return raws.map((raw, i) => lineInfo(raw, s.name, i));
            const tabs = laidOut(raws) ? expandInnerTabs : raw => raw;
            const mixed = mixedParagraphs(raws);
            return raws.map((raw, i) => {
                const text = mixed[i] ? raw : tabs(raw);
                const L = lineInfo(text, s.name, i);
                // (A line whose tabs were set to their stops had a tab
                // after its first word: tableColumns still reads its table
                // at tab stops, as for the line as written, #513. Only
                // such a line, so a build that set no tab is the one
                // before #925.)
                if (text !== raw) {
                    L.innerTab = true;
                    reading.set.add(lineKey(L));
                }
                return L;
            });
        });
        undoDigitLabels(all);
        if (leadReading && leadReading.on) leadReading.alls.push(all);
        // (Key=value rows of one pair, #984: joined, unless kvOff keeps
        // the reading of generate-core/60: a row of one pair that joins
        // no table, a lone key=value line (no key=value line at its indent
        // just above or below it), or a value a pair split leaves holding
        // "=". No quote test: quotes are cell text, and a value they
        // or any other mark wrap is left to heuristicCandidate's gate on
        // 60's template, #984 review r985c M1.)
        const joins = all.flatMap(joinOnePairs);
        const joined = new Set(joins.map(x => x.L));
        const val = p => [p.tok.text.slice(p.key.length + 1)].concat(p.toks.map(t => t.text)).join(' ');
        const cut = p => /=/.test(val(p));
        const kvL = L => L && L.kind !== 'blank' && L.tokens && L.tokens.length > 0 ? L.eq || eqOf(L.tokens, 1) : null;
        kvOff = kvForce || !kvOn || all.some(ls => ls.some((L, i) => {
            const e = kvL(L);
            if (!e) return false;
            const near = M => kvL(M) && M.indent === L.indent;
            return e.pairs.some(cut) || (!L.eq && !joined.has(L)) || (!near(ls[i - 1]) && !near(ls[i + 1]));
        }));
        if (!kvOff) joins.forEach(({ L, e }) => {
            L.eq = e;
            L.eqOne = true;
            L.kind = 'data';
        });
        all.forEach(lines => lines.forEach(L => sampleLines.set(L, lines)));
        all.forEach(lines => sampleSets.set(lines, all));
        // Tables drawn with "|" borders (#600.4) are read first; the rest
        // of each sample sees a blank line in their place.
        const piped = pipeTables(ctx, all);
        // The other passes see, in a table's place, its first row standing
        // for the table (pipeItem) and its frame and header lines
        // (pipeVoid: structure gives them to the void group in their
        // place), each a copy of kind "pipe" at its own indent, so a
        // table inside a section stays in the section's records; its
        // other rows are left out, as codeTable's are.
        const stand = (L, extra) => Object.assign({}, L, { kind: 'pipe', of: L }, extra);
        const rest = piped ? all.map(lines => lines.filter(L => !piped.taken.has(L) || piped.first.has(L) || piped.voids.has(L)).map(L => {
            if (piped.first.has(L)) return stand(L, { pipeItem: piped.first.get(L) });
            if (piped.voids.has(L)) return stand(L, { pipeVoid: piped.voids.get(L) });
            return L;
        })) : all;
        const varying = varyingLegendLabels(rest);
        rest.forEach(lines => markLegends(lines, varying));
        rest.forEach(markPadded);
        joinGluedLabels(rest);
        rest.forEach(markSequence);
        // A label padded in one place is one everywhere (one group matches
        // it), also where its words are further apart ("PCB      Version :").
        const padded = new Set(rest.flat().filter(L => L.pkv).map(pkvKey));
        rest.flat().forEach(L => {
            const q = !L.pkv && !L.legend && L.kind !== 'blank' && (pkvOf(L.raw) || pkvOf(L.indent + L.body.replace(/\s+/g, ' ')));
            if (q && padded.has(`${L.indent}|${q.label}`)) setPadded(L, q);
        });
        promoteText(rest);
        markLabelValues(rest);
        markValueLeads(rest);
        // A code column (#605): its rows are one group, read before the
        // rest of each sample, which never sees them.
        const coded = codeTable(ctx, rest);
        const toRead = rest.map(lines => (coded ? lines.filter(L => !coded.taken.has(L)) : lines));
        markGoesOn(toRead);
        const perSample = toRead.map(lines => structure(lines, 0));
        poolEqRules(perSample);
        const top = buildLevel(ctx, perSample.map(items => [items]), 1);
        if (coded) [{ group: coded.group, first: coded.first }].concat(coded.extra).forEach(x => placeGroup(top, x.group, x.first, all));
        return { ctx, groups: top, all };
    }

    // ------------------------------------------- "|" tables (#513, #600.4)

    /**
     * pipeCells reads a row of a table drawn with "|" borders (#513, #600.4:
     * "| 1.11    |100/G    | Up |  30d 2h24m21s|Ena |"): three or more "|",
     * the line starting and ending with one, a letter or digit in a cell,
     * no tab. Each cell is the text between two "|": its value is that text
     * trimmed (it may hold spaces, or be empty), and it is glued to the "|"
     * before (lglue) or after it (rglue) when no space comes between.
     * Returns {indent, layout (the "|" positions), cells}, or null.
     */
    function pipeCells(raw) {
        if (/\t/.test(raw) || UNSAFE.test(raw)) return null;
        const m = /^( *)\|.*\|$/.exec(raw);
        if (!m) return null;
        const pipes = [];
        for (let k = 0; k < raw.length; k++) if (raw[k] === '|') pipes.push(k);
        if (pipes.length < 3) return null;
        const cells = [];
        for (let k = 0; k + 1 < pipes.length; k++) {
            const text = raw.slice(pipes[k] + 1, pipes[k + 1]);
            const value = text.trim();
            cells.push({ text, value, lglue: value !== '' && !/^ /.test(text), rglue: value !== '' && !/ $/.test(text) });
        }
        if (!cells.some(c => /[A-Za-z0-9]/.test(c.value))) return null;
        return { indent: m[1], layout: pipes.join(','), cells };
    }

    // A frame line of a "|" table: a separator line drawn with "|" or "+"
    // ("+------+----+", "|------+----|", "|      |    |").
    const isFrame = L => L.kind === 'sep' && /[|+]/.test(L.body);
    // A row in doubt with no group of its own (ctx.doubts' g): kept in
    // doubt whatever groups the template keeps, so any template line
    // that reads it, in any sample, fails gate 1 (pipeTables, #922).
    const ANY_GROUP = Object.freeze({ anyGroup: true });

    // A "|" table cell's patterns: no "|" in a value (TTP reads "|" in an
    // argument as the end of a function, so it is written \x7c).
    const PIPE_WORD = '[^\\s\\x7c]+';
    const PIPE_CELL = `${PIPE_WORD}(?: +${PIPE_WORD})*`;

    /**
     * pipeTables finds the tables drawn with "|" borders (#513, #600.4):
     * their cells are the text between the "|", so a value with spaces, an
     * empty cell and a value glued to a border are all read where they
     * stand, never a column off.
     *
     * - A block is two or more rows (pipeCells) at one indent with frame
     *   lines between and around them. A block with a row that continues
     *   the one above it (its first cell empty and one other filled:
     *   "|  |  | Mgmt Addr: 192.0.2.1 |"), or with a "Label:value" cell
     *   ("|Serv-Type:ETH |Encrypt:off |"), is no grid and is left to the
     *   other passes.
     * - Segments are runs of rows of one cell count with no frame line
     *   between them. A row's "|" may sit elsewhere than its header's (a
     *   wider value, or a "|" inside one): its cell count places it.
     * - A two-column block is a label table (instance.label: a line per
     *   label, pipeGroup) when its first cells are labels (two or more
     *   letters each, none twice, half or more with no digit), under no
     *   header or a Parameter/Key/Field over Value one; a block whose first
     *   segment heads the rest (below) is a list instead ("Name | Role"
     *   over "alice | admin": names are data).
     * - A header is a segment of at most MAX_STACK rows over a frame line
     *   and then a segment of its cell count, mostly with no digit and no
     *   cell a bare number; rows right above it with no frame between
     *   (a spanning header row, "|Rstp| Designated Root |…|Hops2|") are
     *   header rows too. The segments of its cell count after it are the
     *   table's rows; a row of another cell count under a header is left
     *   unmatched, never a table of its own. A segment of no table is a
     *   title when its cells mostly hold no digit and none is led by one,
     *   else a table with no header (col1, col2, …).
     *
     * Frame lines, headers and titles are the void group's. Returns
     * {taken: the lines read, first: Map of an instance's first row → the
     * instance {key, header, rows, label}, voids: Map of a frame, header
     * or title line → 'sep' | 'header'}, or null when there is no table.
     *
     * Numbered headers of a shape #922 newly takes (pipeRead's fresh) are
     * taken only when no sample holds a stray row of one of them: a row
     * of its indent and cell count outside its block that no table reads
     * and that is no header. Where one does, the input is read again with
     * no such header taken (asBefore): its | tables read exactly as
     * generate-core/55 read them (#922, PR #961 round 7).
     *
     * A stray row (of such a header, or of a numbered header taken, or
     * such a row missing its leading or trailing "|") is in doubt for a
     * template line that doesn't read each of its cells whole (ctx.wholes,
     * readWhole; #965 items 10, 12, 14): the template is unchanged, only
     * gate 1 can fail. Line shapes and positions only, never a cell's
     * text.
     */
    function pipeTables(ctx, all) {
        let out = pipeRead(ctx, all, false, false);
        if (!out.fall) return out.result;
        // (A header over a "|----+----|" rule that would send the input
        // to that fallback isn't taken instead: the input reads as it did
        // before #965 item 13 took that rule, genb s44/b-0865.)
        out = pipeRead(ctx, all, false, true);
        if (!out.fall) return out.result;
        const result = pipeRead(ctx, all, true, true).result;
        if (ctx.wholes) out.strays.forEach(L => { if (!ctx.wholes.includes(L)) ctx.wholes.push(L); });
        return result;
    }

    // nearCells: the cell count of a "|" row that lacks its leading or
    // its trailing "|" ("| 192.0.2.39 | up", "192.0.2.39 | up |"), or 0.
    function nearCells(raw) {
        const b = String(raw).trim();
        if (!b.includes('|') || b.startsWith('|') === b.endsWith('|')) return 0;
        return b.replace(/^\|/, '').replace(/\|$/, '').split('|').length;
    }

    // pipeTables' reading: {result}, or {fall: true, strays} with no line
    // or ctx.doubts changed when a newly taken numbered header has a
    // stray row. asBefore: take no newly taken shape. noPlus: no
    // "|----+----|" rule heads a table (#965 item 13).
    function pipeRead(ctx, all, asBefore, noPlus) {
        const taken = new Set();
        const first = new Map();
        const voids = new Map();
        const BARE = /^-?\d+(?:\.\d+)?$/;
        // Header-only tables (#813): a lone row with no empty cell over a
        // header's own rule, a markdown "|---|" one or a "+===+" one, and
        // no row under it ({indent, n, head}). Its rows, on unseen input,
        // would be read by another table's line of its indent and cell
        // count. ("| Removable disks | | |" over "|---|---|---|" is a
        // section's title, not a header.)
        const lone = [];
        // Rows of a table with no header and no frame under them (#965
        // item 11), left unmatched: checked against the tables below.
        const bare = [];
        // Blocks left unmatched ({indent, n, hs: their header lines'
        // text}), and blocks read as a header printed again after a page
        // break ({block, h, indent, n}): both settled after every block,
        // below (#955).
        const backW = [];
        const pages = [];
        // Blocks under a numbered header of a shape #922 newly takes
        // ({lines, block, n, indent, loud}): settled after every block,
        // below.
        const fresh = [];
        // A line in a header's place (#944, #955): at its sample's (or
        // block's) start, or under a blank, a line that is no "|" row or
        // a frame line, right over a frame line with a "|" row under
        // that. Not under a header's own rule (a row of a one-row table),
        // nor under a frame line drawn as an earlier header's "+===+" or
        // markdown rule since the last blank (a total under a totals
        // rule): those are rows. By positions and rule text only.
        const hpCache = new WeakMap();
        const headPlaces = ls => {
            if (hpCache.has(ls)) return hpCache.get(ls);
            const hp = [];
            let last = -1;
            ls.forEach((L, q) => {
                if (L.kind === 'blank' || (!L.pipeRow && !isFrame(L))) last = -1;
                hp[q] = false;
                if (!L.pipeRow || isFrame(L) || !ls[q + 1] || !isFrame(ls[q + 1]) || !ls[q + 2] || !ls[q + 2].pipeRow) return;
                if (q === 0 || ls[q - 1].kind === 'blank' || (!ls[q - 1].pipeRow && !isFrame(ls[q - 1]))) hp[q] = true;
                else if (isFrame(ls[q - 1])) {
                    const F = ls[q - 1].raw.trim();
                    hp[q] = !(last >= 0 && (last === q - 2 || (ls[last + 1].raw.trim() === F && (F.includes('=') || /^\|[\s:|-]*\|$/.test(F)))));
                }
                if (hp[q]) last = q;
            });
            hpCache.set(ls, hp);
            return hp;
        };
        // (A header line's whole text: #813 and #942 compare headers so,
        // never by what the cells hold.)
        const hText = L => L.pipeRow.cells.map(c => c.value.replace(/\s+/g, ' ')).join('|');
        const GENERIC = L => /^(?:parameters?|keys?|fields?)$/i.test(L.pipeRow.cells[0].value) && /^values?$/i.test(L.pipeRow.cells[1].value);
        all.forEach(lines => lines.forEach(L => {
            if (L.kind !== 'blank' && L.kind !== 'sep') L.pipeRow = pipeCells(L.raw);
        }));
        // A header row repeated in every sample (same indent, "|"
        // positions and cells), as a header is and a data row mostly
        // isn't: the #942 join's evidence where there are two samples or
        // more.
        const cellKey = L => L.indent + '\u0000' + L.pipeRow.layout + '\u0000' + L.pipeRow.cells.map(c => c.value).join('\u0000');
        const inAll = L => all.every(ls => ls.some(M => M.pipeRow && cellKey(M) === cellKey(L)));
        all.forEach(lines => {
            let i = 0;
            while (i < lines.length) {
                if (!lines[i].pipeRow) {
                    i++;
                    continue;
                }
                let j = i;
                while (j < lines.length && (lines[j].pipeRow || isFrame(lines[j])) && lines[j].indent === lines[i].indent) j++;
                const block = lines.slice(i, j);
                // A header over its own rule (a markdown "|---|" one or a
                // "+===+" one, as a header-only table's below) and under a
                // top frame, if any, all at the header's "|" positions,
                // alone; then blank lines; then rows of those positions at
                // its indent, with at most a closing plain "+---+" frame
                // of them, and nothing else of the block: the header's
                // rows, read as if
                // the blank lines were not there (#942), never a lone
                // header over rows it drops as a title. Under a plain
                // "+---+" rule a header is drawn as a row on top of a page
                // is (#918 item 2), so that block is left as it was. By
                // positions only.
                // (gapAt: the first row after the blank lines. Rows over a
                // totals rule have the total right under the rule, so
                // there the header is proven, never in doubt, below.)
                let gapAt = null;
                let gapDoubt = false;
                const hk = block.findIndex(L => L.pipeRow);
                if (hk >= 0 && hk <= 1 && block.length === hk + 2) {
                    const H = block[hk];
                    const at = L => [...L.raw].map((ch, q) => (ch === '|' || ch === '+' ? q : -1)).filter(q => q >= 0).join(',');
                    const own = L => isFrame(L) && !L.pipeRow && at(L) === H.pipeRow.layout;
                    let b = j;
                    while (b < lines.length && lines[b].kind === 'blank') b++;
                    let e = b;
                    while (e < lines.length && lines[e].pipeRow && lines[e].indent === H.indent && lines[e].pipeRow.layout === H.pipeRow.layout) e++;
                    // (The closing frame is a plain "+---+" one: a "|---|"
                    // or "+===+" rule there is a header's own, the line
                    // above it another header-only table's header, #949.)
                    if (e > b && e < lines.length && lines[e].indent === H.indent && own(lines[e]) && lines[e].raw.trim()[0] === '+' && !lines[e].raw.includes('=')) e++;
                    const ends = e >= lines.length || lines[e].indent !== H.indent || !(lines[e].pipeRow || isFrame(lines[e]));
                    const R = block[hk + 1];
                    const ownRule = (/^\|[\s:|-]*\|$/.test(R.raw.trim()) && R.raw.includes('-')) || R.raw.includes('=');
                    // (With two samples or more, H joins only when it is
                    // repeated in every one: "| Mgmt | ok | 3 |" over its
                    // "+===+" rule and a blank line, then "| Total | 2 |
                    // 9 |", is a row over its totals in one sample and
                    // "| Psu | up | 4 |" in another, #949. In one sample
                    // nothing but cell text tells that row from a header:
                    // joined in doubt, the block unmatched, loud.)
                    const proven = all.length === 1 || inAll(H);
                    if (ownRule && block.every((L, q) => q === hk || own(L)) && b > j && e > b && ends && proven) {
                        block.push(...lines.slice(b, e));
                        gapAt = lines[b];
                        gapDoubt = all.length === 1;
                        j = e;
                    }
                }
                const over = lines[i - 1];
                i = j;
                const rows = block.filter(L => L.pipeRow);
                if (rows.length === 1) {
                    const L = rows[0];
                    const k = block.indexOf(L);
                    const rule = block[k + 1];
                    const joints = R => [...R.raw].map((ch, q) => (ch === '|' || ch === '+' ? q : -1)).filter(q => q >= 0).join(',');
                    const own = rule && isFrame(rule) && joints(rule) === L.pipeRow.layout && ((/^\|[\s:|-]*\|$/.test(rule.raw.trim()) && rule.raw.includes('-')) || rule.raw.includes('='));
                    if (own && k <= 1 && block.length <= k + 3 && L.pipeRow.cells.every(c => c.value !== '')) lone.push({ indent: L.indent, n: L.pipeRow.cells.length, head: L.pipeRow.cells.map(c => c.value.replace(/\s+/g, ' ')).join('|') });
                }
                if (rows.length < 2) continue;
                const n = L => L.pipeRow.cells.length;
                if (rows.some((L, k) => k > 0 && n(L) > 2 && L.pipeRow.cells[0].value === '' && L.pipeRow.cells.filter(c => c.value !== '').length === 1)) continue;
                // (Nor is a block with a row of "Label:value" cells,
                // "|Serv-Type:ETH |Encrypt:off |", "|BFD:up |FEC:rs528 |":
                // its labels are read as other lines'. A MAC, an address or
                // a time is no such pair. A row is one of pairs when most of
                // its cells are, or when its other cells are each a typed
                // value: "| Kind:gold | aa:bb:cc:00:11:22 |".)
                const pair = c => {
                    const v = c.value;
                    return /^[A-Za-z][A-Za-z ._()/-]*:(?!:)/.test(v) && !MAC.test(v) && !IPV4.test(v) && !isIPv6(v.replace(/\/\d+$/, '')) && !CLOCK.test(v);
                };
                const typed = v => BARE.test(v) || MAC.test(v) || IPV4.test(v) || PREFIX4.test(v) || isIPv6(v.replace(/\/\d+$/, '')) || CLOCK.test(v);
                if (rows.some(L => {
                    const full = L.pipeRow.cells.filter(c => c.value !== '');
                    const p = full.filter(pair).length;
                    return p * 2 > full.length || (p > 0 && full.every(c => pair(c) || typed(c.value)));
                })) continue;
                const segs = [];
                block.forEach((L, k) => {
                    if (!L.pipeRow) return;
                    const prev = segs[segs.length - 1];
                    if (prev && block[k - 1] === prev.rows[prev.rows.length - 1] && n(prev.rows[0]) === n(L)) prev.rows.push(L);
                    else segs.push({ n: n(L), rows: [L] });
                });
                const cellsOf = s => s.rows.flatMap(L => L.pipeRow.cells.filter(c => c.value !== ''));
                const digits = s => cellsOf(s).filter(c => /\d/.test(c.value)).length * 2 > cellsOf(s).length;
                // (A header row with no frame under it heads the rows
                // right under it as a framed one would: unframedHeads.)
                const framed = (a, b) => b.under === a || block.indexOf(b.rows[0]) > block.indexOf(a.rows[a.rows.length - 1]) + 1;
                // A table break before segment s (after table t's rows):
                // two frame lines in a row, or a frame whose columns are
                // not t's.
                const broken = (t, s) => {
                    // (An unframed header after a frame line starts a
                    // table of its own: "| Vlan | Name | Ports |" after
                    // "| Port | Speed | Status |" rows, #774 review.)
                    if (s.unframed) return true;
                    const prev = t.rows.length ? t.rows[t.rows.length - 1] : t.header[t.header.length - 1];
                    const between = block.slice(block.indexOf(prev) + 1, block.indexOf(s.rows[0]));
                    const cols = L => [...L.raw].map((ch, q) => (ch === '|' || ch === '+' ? q : -1)).filter(q => q >= 0).join(',');
                    const own = cols(t.header[t.header.length - 1]);
                    return between.length >= 2 || between.some(L => cols(L) !== own);
                };
                // A header needs strong evidence (#683 review): the first
                // column's header cell is a word (two or more letters, no
                // digit) whose shape (its runs of capitals, lower-case
                // letters, digits and others) differs from every cell
                // under it ("Port" over "1/1", "Name" over "alice", not
                // "eth0" over "eth1", "Site" over "Tag" or "dave" over
                // "erin"), and no header cell with a digit is of the kind
                // of the cells under it ("1G" over "10G", "2023" over "5":
                // a number, a number with a unit, an address, a MAC, a
                // time). Parameter / Value always heads. With loose, the
                // kind test is skipped (to find a row that is neither).
                const shape = v => v.replace(/[A-Z]+/g, 'A').replace(/[a-z]+/g, 'a').replace(/\d+/g, '0').replace(/\s+/g, ' ');
                const kind = v => (BARE.test(v) ? 'num' : /^-?\d+(?:\.\d+)? ?[A-Za-z%/]+$/.test(v) ? 'unit' : MAC.test(v) ? 'mac' : IPV4.test(v) || isIPv6(v) ? 'ip' : PREFIX4.test(v) ? 'prefix' : CLOCK.test(v) ? 'time' : /\d/.test(v) ? 'digit' : 'word');
                // The rows right above segment k joined to it by nothing or
                // by partial frames only ("|      +--------+---------+"):
                // a spanning header's.
                const joined = (a, b) => block.slice(block.indexOf(a.rows[a.rows.length - 1]) + 1, block.indexOf(b.rows[0])).every(L => !L.pipeRow && /\|\s+\+/.test(L.raw));
                const spanAbove = k => {
                    const out = [];
                    for (let m = k - 1; m >= 0 && joined(segs[m], segs[m + 1]); m--) out.unshift(...segs[m].rows);
                    return out;
                };
                // Rows in a header's place (#813 item 4), in a block with
                // a table break (two frame lines in a row between
                // segments): a segment of at most MAX_STACK rows at the
                // block's start or right after such a break, with a frame
                // line right under it. Structure only, never a cell's
                // text.
                const gap = (a, b) => block.indexOf(b.rows[0]) - block.indexOf(a.rows[a.rows.length - 1]) - 1;
                const placed = new Set();
                const breakBefore = m => m > 0 && gap(segs[m - 1], segs[m]) >= 2 && block.slice(block.indexOf(segs[m - 1].rows[segs[m - 1].rows.length - 1]) + 1, block.indexOf(segs[m].rows[0])).every(isFrame);
                if (segs.some((x, m) => breakBefore(m))) {
                    segs.forEach((x, m) => {
                        const after = block[block.indexOf(x.rows[x.rows.length - 1]) + 1];
                        if ((m === 0 || breakBefore(m)) && after && isFrame(after) && x.rows.length <= MAX_STACK) x.rows.forEach(L => placed.add(L));
                    });
                }
                // A header proven by its rule (#918 item 1, as scopeProven
                // proves one): segment s stands at the block's start or
                // right under a frame line, a header's own rule is right
                // under it (a markdown "|---|" one or a "+===+" one) and
                // the next segment's rows right under that, and no other
                // frame line of the table (the one above s, those between
                // its rows or right after them, up to a table break) is of
                // that rule (over a markdown "|---|" rule, one line only:
                // a stacked header over one is left to the tests below,
                // as before). Where
                // the word-shape test would read the block as headerless
                // (a capitalized row under s: "| Mgmt | up |", "| Total |
                // 740 |"), such a row may still be rows over a totals rule
                // (r937a A4, A5): the block is in doubt (amb), unmatched
                // and loud, never a header read as a row or rows dropped
                // as a header. Under a plain "+---+" rule, or one that
                // frames rows too, a header stands as a row on top of a
                // page does (r912a M1d, M3d), and the word-shape test
                // decides as before.
                const mdRule = L => !!L && isFrame(L) && /^\|[\s:|-]*\|$/.test(L.raw.trim()) && L.raw.includes('-');
                const ruled = (s, k) => {
                    const next = segs[k + 1];
                    if (!next || next.n !== s.n || s.rows.length > MAX_STACK) return false;
                    const h0 = block.indexOf(s.rows[0]);
                    const hz = block.indexOf(s.rows[s.rows.length - 1]);
                    if (h0 > 0 && !isFrame(block[h0 - 1])) return false;
                    const rule = block[hz + 1];
                    if (!rule || !isFrame(rule) || block[hz + 2] !== next.rows[0]) return false;
                    if (!(mdRule(rule) && s.rows.length === 1) && !rule.raw.includes('=')) return false;
                    const frames = h0 > 0 ? [block[h0 - 1]] : [];
                    for (let q = hz + 2; q < block.length; q++) {
                        if (block[q].pipeRow) continue;
                        frames.push(block[q]);
                        if (block[q + 1] && !block[q + 1].pipeRow) break;
                    }
                    return !frames.some(L => L.raw.trim() === rule.raw.trim());
                };
                // amb: a placed row alone made a header of s (below).
                let amb = false;
                // inDoubt: a ruled header the word-shape test reads as a row
                // (ruled, below): its lines may be rows, so they get no void
                // line of their text either, which would match them (and a
                // like row of another sample) as a header and drop them
                // silently (r937a B6). They are left to the rows' lines, or
                // unmatched.
                let inDoubt = false;
                const heads = (s, k, loose) => { const r = heads0(s, k, loose); if (r && r.amb) { if (!loose) amb = true; if (!loose && r.doubt) inDoubt = true; return true; } return !!r; };
                const heads0 = (s, k, loose) => {
                    const next = segs[k + 1];
                    if (!next || !framed(s, next) || next.n !== s.n || s.rows.length > MAX_STACK) return false;
                    if (s.n === 2 && s.rows.every(GENERIC)) return true;
                    // (No header cell is a value of its column in any row of
                    // its width in the block: "| Mgmt | up |" over "| eth0 |
                    // down |" and "| eth1 | up |" is a row.)
                    // (Nor of a row that stands where another table's
                    // header does, placed: "| Slot | Temp | Desc |" after
                    // a table break doesn't make "Desc" a value, #813.)
                    // A placed row may also be a plain data row (an
                    // every-row framed table: "| eth1 | up |" after a
                    // break). Only a placed row that repeats one of s's
                    // rows (a repeated header) is surely left out; when a
                    // different placed row alone decides, s may be a
                    // header or a row: amb, and the block stays unmatched
                    // (loud, #813).
                    const txt = L => L.pipeRow.cells.map(c => c.value).join('|');
                    const same = L => s.rows.some(S => txt(S) === txt(L));
                    const valuesBy = keep => q => new Set(rows.filter(L => n(L) === s.n && !s.rows.includes(L) && keep(L)).map(L => L.pipeRow.cells[q].value).filter(Boolean));
                    const clash = vf => s.rows.some(L => L.pipeRow.cells.some((c, q) => c.value !== '' && vf(q).has(c.value)));
                    if (clash(valuesBy(L => !placed.has(L)))) return false;
                    // (A repeat proves a header only where the rule under
                    // s differs from the frames between its rows: in an
                    // every-row framed table with one rule throughout, a
                    // row on top of every page may be a data row: loud,
                    // #813.)
                    const under = L => block[block.indexOf(L) + 1];
                    const sRule = under(s.rows[s.rows.length - 1]);
                    const uniform = next.rows.length === 1 && !!under(next.rows[0]) && isFrame(under(next.rows[0])) && !!sRule && under(next.rows[0]).raw.trim() === sRule.raw.trim();
                    const ambiguous = clash(valuesBy(L => !(placed.has(L) && same(L) && !uniform)));
                    // (A header row whose first cell is empty takes it from
                    // the spanning rows above it: "| Port | Link |" over a
                    // partial frame and "|      | State | Speed |".)
                    const h0 = s.rows.concat(spanAbove(k)).map(L => L.pipeRow.cells[0].value).find(Boolean);
                    const b0 = next.rows.map(L => L.pipeRow.cells[0].value).filter(Boolean);
                    // ("##" over row numbers counts when the header's other
                    // cells are mostly words.)
                    const words = cellsOf(s).filter(c => /[A-Za-z]{2}/.test(c.value) && !/\d/.test(c.value)).length * 2 > cellsOf(s).length;
                    const word0 = h0 && !/\d/.test(h0) && (/^[A-Za-z][A-Za-z .()/_-]*$/.test(h0) && /[A-Za-z]{2}/.test(h0) ? true : /^[^\sA-Za-z0-9]+$/.test(h0) && words);
                    if (!word0 || b0.length === 0) return false;
                    const clashShape = b0.some(v => shape(v) === shape(h0));
                    if (clashShape && !ruled(s, k)) return false;
                    // (A ruled s the shape test reads as a row is in doubt
                    // where it would head: loud, never headed, r937a.)
                    // (Not where blank lines part the rule from the rows
                    // under it, #942: a total sits right under its rule.)
                    const doubt = clashShape && next.rows[0] !== gapAt ? { amb: true, doubt: true } : null;
                    if (loose) return doubt || (ambiguous ? { amb: true } : true);
                    // (A one-row header has no bare number: "| Rack id | 0 |"
                    // is a row. A ruler of port numbers is a stacked
                    // header's.)
                    if (s.rows.length === 1 && cellsOf(s).some(c => BARE.test(c.value))) return false;
                    const ok = !s.rows.some(L => L.pipeRow.cells.some((c, q) => {
                        if (!/\d/.test(c.value)) return false;
                        const under = next.rows.map(R => R.pipeRow.cells[q].value).filter(Boolean);
                        return under.some(v => kind(v) === kind(c.value));
                    }));
                    if (ok && doubt) return doubt;
                    return ok && ambiguous ? { amb: true } : ok;
                };
                // An unframed header (#770 item 1): the first row of a
                // segment at the block's start or after a frame line, over
                // the rest with no frame between ("| Port | Speed |" right
                // over "| Gi0/1 | 1000 |"), heads them when every cell is
                // a word of letters (no digit, none empty, "##" is no
                // word; three or more of them) of another shape than every cell under it ("Port"
                // over "Gi0/1", "Status" over "up"; not "Mgmt | up" over
                // "eth0 | down", nor "alice" over "bob"), and it has a
                // header's evidence (heads) over them. Else it stays a
                // row, as base reads it.
                for (let k = segs.length - 1; k >= 0; k--) {
                    const s = segs[k];
                    // (Three columns at least, a digit in the rows: a
                    // two-column block may be labels and values, "| Key
                    // Status | Generated |" over "| Key Fingerprint [MD5]
                    // | 1a:1d:… |". A capital starting each cell: "|
                    // default | via | blackhole |" or "| mgmt | enabled |
                    // auto |" over rows is a row, #774 review.)
                    if (s.rows.length < 2 || s.n < 3 || (k > 0 && !framed(segs[k - 1], s))) continue;
                    // (Under a framed header of its cell count, a row group
                    // after a frame line is the table's rows, its first row
                    // too, when a cell of that row is a value of its
                    // column in another row (any case): "| Mgmt | Auto |
                    // Down |" under a framed "| Port | Speed | Status |"
                    // over "down" rows, #775. "| Name | Vlan | Mode |",
                    // whose words are no values there, is another table's
                    // header, #783 review.)
                    const seen = q => new Set(rows.filter(L => n(L) === s.n && L !== s.rows[0]).map(L => L.pipeRow.cells[q].value.toLowerCase()).filter(Boolean));
                    if (segs.slice(0, k).some((h, m) => h.n === s.n && !h.unframed && heads(h, m)) &&
                        s.rows[0].pipeRow.cells.some((c, q) => seen(q).has(c.value.toLowerCase()))) continue;
                    if (!s.rows.slice(1).some(L => L.pipeRow.cells.some(c => /\d/.test(c.value)))) continue;
                    const top = s.rows[0].pipeRow.cells;
                    if (!top.every(c => /^[A-Z][A-Za-z .()/_-]*$/.test(c.value) && /[A-Za-z]{2}/.test(c.value))) continue;
                    if (s.rows.slice(1).some(L => L.pipeRow.cells.some((c, q) => c.value !== '' && shape(c.value) === shape(top[q].value)))) continue;
                    const head = { n: s.n, rows: [s.rows[0]], unframed: true };
                    const rest = { n: s.n, rows: s.rows.slice(1), under: head };
                    segs.splice(k, 1, head, rest);
                    if (!heads(head, k)) segs.splice(k, 2, s);
                }
                // Labels: two or more letters each, none twice, half or
                // more with no digit, and (with no Parameter / Value
                // header) half or more of several words ("Inner TPID
                // State", "Rack id"): one-word cells, "alice", "Site",
                // may be data.
                const labels = (ls, generic) => ls.length > 0 && ls.every(v => /[A-Za-z]{2}/.test(v)) && ls.filter(v => !/\d/.test(v)).length * 2 >= ls.length && new Set(ls).size === ls.length &&
                    (generic || ls.filter(v => / /.test(v)).length * 2 >= ls.length);
                // (With no Parameter / Value header, values all of one
                // typed kind, "| New York Office | 10.0.0.1 |", make the
                // first cells names, not labels.)
                const oneKind = rs => {
                    const ks = new Set(rs.map(L => L.pipeRow.cells[1].value).filter(Boolean).map(kind));
                    return ks.size === 1 && ['num', 'ip', 'mac', 'prefix'].includes([...ks][0]);
                };
                const data2 = rows.filter(L => !GENERIC(L));
                const generic2 = rows.some(GENERIC);
                const labelBlock = rows.every(L => n(L) === 2) && !(heads(segs[0], 0) && !GENERIC(segs[0].rows[0])) && labels(data2.map(L => L.pipeRow.cells[0].value.replace(/\s+/g, ' ')), generic2) && (generic2 || !oneKind(data2));
                // A numbered header (#810): a row of numbers ("| 1 | 2 |
                // 3 |", slots) or of words and numbers ("| Slot | 1 | 2
                // |"), which heads above can't take for a header by its
                // text, heads by where it stands: the block's first row,
                // under a top frame (or over a markdown "|---|---|" rule),
                // over one rule jointed at its own "|", and over rows of
                // its cell count. Structure decides, never a cell's text
                // (#809): when a rule like the one under it also runs
                // between the rows below it ("| 1 | 2 |" ruled off as
                // every row is), it may as well be the first row, and the
                // block is left unmatched (loud). Else (no such place) it
                // is read as before.
                let newShape = false;
                const numbered = (() => {
                    const s = segs[0];
                    // (A label table stays one: "|Shelf id | 7|".)
                    // (Stacked rows of numbers head as one does, each a
                    // row of the header: "| 1 | 2 |" over "| 3 | 4 |",
                    // #825 item 1.)
                    if (labelBlock || !s || s.rows.length > MAX_STACK || block[0] !== s.rows[0]) return null;
                    const top = s.rows[s.rows.length - 1];
                    // (A number with a unit, a slot or a sign, "1G",
                    // "1/1", "-1", "+1" or "-1.5" (#922 item 1), is a
                    // number cell too, #825 item 1:
                    // each names its own column, cellName. Such a row,
                    // and each row of a stacked header, has no empty
                    // cell: "| Memory Total | 1.0G | | |" over a rule is
                    // a row, as before.)
                    const plain = v => /^\d+(?:\.\d+)?$/.test(v);
                    const wide = v => /^[+-]\d+(?:\.\d+)?$|^\d+[A-Za-z]{1,2}$|^\d+(?:\/\d+)+$/.test(v);
                    if (!s.rows.every(L => {
                        const full = L.pipeRow.cells.filter(c => c.value !== '');
                        const strict = s.rows.length > 1 || full.some(c => wide(c.value));
                        if (strict && full.length !== L.pipeRow.cells.length) return false;
                        return full.some(c => plain(c.value) || wide(c.value)) && full.every(c => plain(c.value) || wide(c.value) || /^[A-Za-z][A-Za-z .()/_#-]*$/.test(c.value));
                    })) return null;
                    if (heads(s, 0)) return null;
                    const rule = block[s.rows.length];
                    const joints = L => [...L.raw].map((ch, q) => (ch === '|' || ch === '+' ? q : -1)).filter(q => q >= 0).join(',');
                    // (A rule of "|" and "-" or "=", "|---|---|" or
                    // "|===|===|", heads with no top frame; one with a
                    // joint per "|" of the row heads where its joints
                    // stand elsewhere, "| 1    | 2    |" over "|---|---|",
                    // #922 item 2. Any other rule's joints stand at the
                    // row's "|". Such a rule and the row are counted by
                    // their "|" alone: a "+" in a cell, "| +1 | 2 |", is
                    // no joint.)
                    // (So does an aligned "|----+----|" rule, its "+"
                    // joints at the row's "|", #965 item 13.)
                    const pipeRule = !!rule && (/^\|[\s:|=-]*\|$/.test(rule.raw.trim()) || (!noPlus && /^\|[\s:|+=-]*\|$/.test(rule.raw.trim()) && joints(rule) === top.pipeRow.layout)) && /[-=]/.test(rule.raw) && rule.indent === top.indent;
                    const bars = L => [...L.raw].filter(ch => ch === '|').length;
                    if (!rule || !isFrame(rule) || (joints(rule) !== top.pipeRow.layout && !(pipeRule && bars(rule) === bars(top)))) return null;
                    const framedTop = !!over && isFrame(over) && over.indent === top.indent;
                    if (!framedTop && !pipeRule) return null;
                    if (!segs[1] || segs[1].n !== s.n || block[s.rows.length + 1] !== segs[1].rows[0]) return null;
                    let m = 1;
                    while (segs[m + 1] && segs[m + 1].n === s.n) m++;
                    const last = segs[m].rows[segs[m].rows.length - 1];
                    const between = block.slice(s.rows.length + 1, block.indexOf(last)).filter(L => !L.pipeRow);
                    // (A shape generate-core/55 did not take for a numbered
                    // header: a "+1" or "-1.5" cell, a "|===|" rule, or a
                    // rule whose joints stand elsewhere, #922 items 1, 2.)
                    const oldWide = v => /^-\d+$|^\d+[A-Za-z]{1,2}$|^\d+(?:\/\d+)+$/.test(v);
                    const oldCells = s.rows.every(L => L.pipeRow.cells.every(c => c.value === '' || plain(c.value) || oldWide(c.value) || /^[A-Za-z][A-Za-z .()/_#-]*$/.test(c.value)));
                    // (An aligned "|----+----|" rule is the shape of its
                    // "|----|----|" twin, read the same way, #965 item 13,
                    // r967a MUST-FIX 4.)
                    const oldRule = joints(rule) === top.pipeRow.layout && (framedTop || (/^\|[\s:|+-]*\|$/.test(rule.raw.trim()) && rule.raw.includes('-')));
                    newShape = !(oldCells && oldRule);
                    // (Not where such a header of the input has a stray
                    // row: read as generate-core/55 did, pipeTables.)
                    if (newShape && asBefore) return null;
                    if (between.some(L => L.raw.trim() === rule.raw.trim())) return 'loud';
                    // (Over a rule whose joints stand elsewhere than the
                    // row's "|", the row may as well be a first record
                    // over a rule drawn by hand: "| -0.5 | 2G |" over
                    // "|-|---|". It heads, and its rows are in doubt, so
                    // neither reading passes gate 1 (owner decision,
                    // #922 item 2, PR #961).)
                    return joints(rule) === top.pipeRow.layout ? 'head' : 'unaligned';
                })();
                if (numbered && newShape) fresh.push({ block, n: segs[0].n, indent: segs[0].rows[0].indent, loud: numbered === 'loud' });
                if (numbered === 'loud') {
                    block.forEach(L => {
                        taken.add(L);
                        if (!L.pipeRow) voids.set(L, 'sep');
                    });
                    continue;
                }
                const found = [];
                const role = new Map(); // row → 'header' | 'stray'
                let headless = false;
                if (labelBlock) {
                    // (A label with no value is a void line.)
                    rows.filter(L => GENERIC(L) || L.pipeRow.cells[1].value === '').forEach(L => role.set(L, 'header'));
                    found.push({ label: true, header: null, rows: data2.filter(L => L.pipeRow.cells[1].value !== '') });
                } else {
                    let table = null;
                    let unsure = false;
                    // (A segment after a table break, framed under as a
                    // header is, with no rows of its cell count under it:
                    // a header-only table's header, or a one-row table,
                    // the same lines. Its block is left unmatched, #813.)
                    const rowless = (s, k) => {
                        const next = segs[k + 1];
                        const after = block[block.indexOf(s.rows[s.rows.length - 1]) + 1];
                        return breakBefore(k) && s.rows.length <= MAX_STACK && !!after && isFrame(after) && (!next || next.n !== s.n || gap(s, next) >= 2);
                    };
                    segs.forEach((s, k) => {
                        if (k === 0 && numbered) {
                            s.rows.forEach(L => role.set(L, 'header'));
                            table = { n: s.n, header: s.rows.slice(), rows: [], numbered: true, unaligned: numbered === 'unaligned' };
                            found.push(table);
                            return;
                        }
                        // Under a table of its cell count, a segment starts
                        // a new table only after a table break and with a
                        // header's evidence; one that would head with no
                        // break is unsure (and, over a single row, so is
                        // that row): both are left unmatched. Else it is
                        // more rows ("| Flash | 512MiB |" between frames).
                        if (table && table.header && s.n === table.n) {
                            if (heads(s, k) && broken(table, s)) {
                                s.rows.forEach(L => role.set(L, 'header'));
                                table = { n: s.n, header: s.rows.slice(), rows: [] };
                                found.push(table);
                                return;
                            }
                            if (broken(table, s) && rowless(s, k)) {
                                s.rows.forEach(L => role.set(L, 'stray'));
                                headless = true;
                                lone.push({ indent: s.rows[0].indent, n: s.n, head: s.rows.map(L => L.pipeRow.cells.map(c => c.value.replace(/\s+/g, ' ')).join('|')).join('/') });
                                return;
                            }
                            if (heads(s, k) && !s.rows.every(GENERIC)) {
                                s.rows.forEach(L => role.set(L, 'stray'));
                                if (segs[k + 1].rows.length === 1) unsure = segs[k + 1];
                                return;
                            }
                            if (unsure === s) {
                                s.rows.forEach(L => role.set(L, 'stray'));
                                return;
                            }
                            table.rows.push(...s.rows);
                            return;
                        }
                        if (heads(s, k)) {
                            const above = spanAbove(k).filter(L => !(table && table.rows.includes(L)));
                            const header = above.concat(s.rows);
                            header.forEach(L => role.set(L, 'header'));
                            table = { n: s.n, header, rows: [] };
                            found.push(table);
                            return;
                        }
                        if (table && table.header) {
                            // (Rows right above the next header are its own.)
                            let m = k;
                            while (segs[m + 1] && !framed(segs[m], segs[m + 1])) m++;
                            if (m > k && heads(segs[m], m)) return;
                            // (A title over a later header: "| Port Table |
                            // Operational Status |".)
                            if (!digits(s) && !cellsOf(s).some(c => /^\d/.test(c.value)) && segs.slice(k + 1).some((x, q) => heads(x, k + 1 + q))) {
                                s.rows.forEach(L => role.set(L, 'header'));
                                return;
                            }
                            s.rows.forEach(L => role.set(L, 'stray'));
                            return;
                        }
                        if (table && !table.header && s.n === table.n) {
                            table.rows.push(...s.rows);
                            return;
                        }
                        // (A row that would head the rows under it but for
                        // the kind of a cell with a digit, "| Port | Speed |
                        // 2023 |", may be a header or a row: it is left
                        // unmatched rather than guessed.)
                        if (!table && heads(s, k, true)) {
                            s.rows.forEach(L => role.set(L, 'stray'));
                            return;
                        }
                        // (So is a row placed as a header, words only over
                        // rows of its cell count, without a header's
                        // evidence: "| Area | Size |" over "| Ram | 256MiB
                        // |" may be either.)
                        const next = segs[k + 1];
                        if (!table && next && framed(s, next) && next.n === s.n && s.rows.length <= MAX_STACK && !digits(s) && !cellsOf(s).some(c => /^\d/.test(c.value))) {
                            s.rows.forEach(L => role.set(L, 'stray'));
                            return;
                        }
                        // (A title holds mostly words and no cell led by
                        // a digit, and no segment of its cell count is
                        // rows: "| alice | admin |" and "| bob | user |"
                        // with a frame between are rows.)
                        const twin = segs.some((x, m) => m !== k && x.n === s.n);
                        if (!digits(s) && !cellsOf(s).some(c => /^\d/.test(c.value)) && !twin) {
                            // (Not two or more rows of two or more cells
                            // with no frame under them: rows of a table
                            // with no header as well as a title, left
                            // unmatched rather than ignored, #965 item 11.)
                            // (Nor a stacked header over its rows after
                            // blank lines: "| Local | Remote |" / "| Port |
                            // Port |", a blank, then "| 10 | 20 |", the
                            // next line rows of its indent and cell count,
                            // read as before, r967a MUST-FIX 2; a stack
                            // under a rule or other rows is rows, genb
                            // s55/b-0296.)
                            const after = block[block.indexOf(s.rows[s.rows.length - 1]) + 1];
                            let q = j;
                            while (q < lines.length && lines[q].kind === 'blank') q++;
                            const below = !after && q > j && s.rows[0] === block[0] && !(over && (over.pipeRow || isFrame(over))) && lines[q] && lines[q].pipeRow && !isFrame(lines[q]) && lines[q].indent === block[0].indent && lines[q].pipeRow.cells.length === s.n;
                            const role1 = s.rows.length > 1 && s.n > 1 && !(after && isFrame(after)) && !below ? 'stray' : 'header';
                            s.rows.forEach(L => role.set(L, role1));
                            if (role1 === 'stray') bare.push(...s.rows);
                            return;
                        }
                        table = { n: s.n, header: null, rows: s.rows.slice() };
                        found.push(table);
                    });
                }
                // A two-column table under no header or a Parameter/Key/
                // Field over Value one is a label table when its first
                // cells are labels.
                found.forEach(t => {
                    const generic = !!t.header && t.header.every(GENERIC);
                    if (t.label || t.n !== 2 || (t.header && !generic) || !labels(t.rows.map(L => L.pipeRow.cells[0].value.replace(/\s+/g, ' ')), generic) || (!generic && oneKind(t.rows))) return;
                    t.label = true;
                    t.rows.filter(L => L.pipeRow.cells[1].value === '').forEach(L => role.set(L, 'header'));
                    t.rows = t.rows.filter(L => L.pipeRow.cells[1].value !== '');
                });
                const tables = found.filter(t => t.rows.length > 0);
                // A row left unmatched must stay so. When a header-less
                // table's captures would read it anyway ("| dave | ops |"
                // over "| erin | dev |"), it is one of that table's rows:
                // plain values, no header guessed. Under a header, the
                // block is read as other lines are.
                // (A one-sample #942 join is in doubt, #949.)
                if (gapDoubt) {
                    amb = true;
                    inDoubt = true;
                }
                let back = headless || amb;
                // (When every line in a header's place of H's indent and
                // cell count, in every sample, is H's own text, there is
                // no other header of that width, #955.)
                const headText = hText;
                const inHeadPlace = (ls, q) => headPlaces(ls)[q];
                const oneHead = H => {
                    const h = headText(H);
                    return all.every(ls => ls.every((L, q) => !L.pipeRow || L.indent !== H.indent || L.pipeRow.cells.length !== H.pipeRow.cells.length || !inHeadPlace(ls, q) || headText(L) === h));
                };
                // (Not a line in a header's place whose rule is used again
                // in the block, #944 items 1 and 3: at the block's start
                // or right under a frame line, over a header's own rule (a
                // "+===+" one, or a markdown "|---|" one under one line)
                // with rows of its cell count right under that, and a
                // frame line of that rule's text further down: a second
                // table drawn right under the first's closing frame, or a
                // totals row between two such rules. It may be a header
                // or a row, so the block is in doubt: loud, never read as
                // a header-less table's row, which merged same-width
                // tables under different headers into one group. By
                // positions and rules only.)
                const headPlace = L => {
                    const k = segs.findIndex(x => x.rows.includes(L));
                    const s = segs[k];
                    if (!s || !segs[k + 1] || segs[k + 1].n !== s.n || s.rows.length > MAX_STACK) return false;
                    const h0 = block.indexOf(s.rows[0]);
                    const hz = block.indexOf(s.rows[s.rows.length - 1]);
                    if (h0 > 0 && !isFrame(block[h0 - 1])) return false;
                    const rule = block[hz + 1];
                    if (!rule || !isFrame(rule) || block[hz + 2] !== segs[k + 1].rows[0]) return false;
                    if (!(mdRule(rule) && s.rows.length === 1) && !rule.raw.includes('=')) return false;
                    // (Between two frame lines of one text, right under
                    // a header whose text every line in a header's place
                    // of its indent and cell count has: a totals row of
                    // that one table, a row. Under another header text
                    // beside it, it stays in doubt.)
                    if (h0 > 1 && block[h0 - 1].raw.trim() === rule.raw.trim() && block[h0 - 2].pipeRow && !isFrame(block[h0 - 2]) && oneHead(block[h0 - 2])) return false;
                    return block.some((F, q) => q !== hz + 1 && isFrame(F) && !F.pipeRow && F.raw.trim() === rule.raw.trim());
                };
                // (A header printed again after a page break, #955: every
                // doubted line is one text, every line of the block is of
                // its cell count, and every line in a header's place or
                // read as a header is that text (or a row right under that
                // header's own rule). Such a block is kept, its line read
                // as a row, only when the check after every block below
                // finds that header read as one table's elsewhere and no
                // other table of its width; else it is in doubt, as any
                // other. By the lines' whole text, as #813 and #942.)
                const doubt0 = inDoubt;
                const hp0 = rows.filter(L => {
                    if (role.get(L) !== 'stray') return false;
                    const t = tables.find(x => !x.label && n(L) === x.n && pipeReads(x.rows, L));
                    return t && !t.header && headPlace(L);
                });
                const pageH = !doubt0 && hp0.length && hp0.every(L => headText(L) === headText(hp0[0])) && rows.every(L => n(L) === n(hp0[0])) && block.every((L, q) => !L.pipeRow || isFrame(L) || (!(inHeadPlace(block, q) && !(q > 0 && block[q - 1].raw.trim() === block[block.indexOf(hp0[0]) + 1].raw.trim())) && role.get(L) !== 'header') || headText(L) === headText(hp0[0])) ? headText(hp0[0]) : null;
                rows.filter(L => role.get(L) === 'stray').forEach(L => {
                    const t = tables.find(x => !x.label && n(L) === x.n && pipeReads(x.rows, L));
                    if (!t) return;
                    if (!t.header && headPlace(L) && pageH !== null && headText(L) === pageH) {
                        if (!pages.some(P => P.block === block)) pages.push({ block, h: pageH, indent: L.indent, n: n(L) });
                    } else if (!t.header && headPlace(L)) {
                        back = true;
                        inDoubt = true;
                        return;
                    }
                    if (t.header) back = true;
                    role.delete(L);
                    t.rows.splice(t.rows.findIndex(R => block.indexOf(R) > block.indexOf(L)) >>> 0, 0, L);
                });
                // (A header with no rows of its own while rows of its cell
                // count in its block are left unmatched (stray: "| rear |
                // failed |" over a "+===+" rule and a total, #944 item 3,
                // or rows under a plain "+---+" rule) is a header-only
                // table's for the tables beside it, #813: a same-width
                // table under another header would read those rows with
                // gate 1 passing. Not where every line in a header's
                // place of its indent and cell count is that header's
                // text (oneHead, #955): there is no other header.)
                if (!back) {
                    found.filter(t => t.header && !t.label && t.rows.length === 0 && rows.some(L => role.get(L) === 'stray' && n(L) === t.n)).filter(t => {
                        const H = t.header.find(L => n(L) === t.n);
                        return H && !oneHead(H);
                    }).forEach(t => {
                        lone.push({ indent: t.header[0].indent, n: t.n, head: t.header.filter(L => n(L) === t.n).map(L => L.pipeRow.cells.map(c => c.value.replace(/\s+/g, ' ')).join('|')).join('/') });
                    });
                }
                // (Then its rows are left unmatched, its frames and header
                // lines the void group's: never read by guess.)
                if (back) {
                    new Set(rows.map(n)).forEach(w => backW.push({ indent: rows[0].indent, n: w, hs: rows.filter(L => n(L) === w && role.get(L) === 'header').map(hText) }));
                    block.forEach(L => {
                        taken.add(L);
                        if (!L.pipeRow) voids.set(L, 'sep');
                        else if (role.get(L) === 'header' && !inDoubt) voids.set(L, 'header');
                    });
                    // (A block in doubt is no table, but its rows may be a
                    // table's: same-width tables beside it, in any sample,
                    // can't be told from it, so they are left unmatched as
                    // beside a header-only one, #813, r937b.)
                    if (inDoubt) new Set(rows.map(n)).forEach(w => lone.push({ indent: rows[0].indent, n: w, head: '\u0000doubt' }));
                    continue;
                }
                tables.forEach(t => {
                    t.block = block;
                    const head = t.header ? t.header.filter(L => n(L) === t.n).map(L => L.pipeRow.cells.map(c => c.value.replace(/\s+/g, ' ')).join('|')).join('/') : '';
                    t.key = `${t.rows[0].indent}|${t.label ? 'label' : t.n}|${head}`;
                    t.pipe = true;
                    first.set(t.rows[0], t);
                });
                block.forEach(L => {
                    taken.add(L);
                    if (!L.pipeRow) voids.set(L, 'sep');
                    else if (role.get(L) === 'header' || (!tables.some(t => t.rows.includes(L)) && role.get(L) !== 'stray')) voids.set(L, 'header');
                });
            }
        });
        // Tables of one indent and cell count under different headers
        // can't be told apart by a template line (it sees no column
        // widths, and no header above it): their rows are left unmatched
        // (#813). Whether one table's captures read the other's sample
        // rows is no test: an unseen "| fan3 | 12 |" under Fan|Status is
        // read by a Sensor|Temp line whose sample rows hold no "ok", and a
        // value's kind never decides a table (#809).
        const insts = [...first.values()].filter(t => !t.label);
        const back = new Set();
        // Unless structure proves each one's header (#920, scopeProven):
        // then each table's group starts on its own header and ends on
        // the others' (pipeScopes), and a row is read under the header it
        // sits under. Settled below, after the other rules leave blocks
        // unmatched.
        const clashes = new Map(); // indent|n → [inst]
        insts.forEach(a => insts.forEach(b => {
            if (a.key === b.key || a.n !== b.n || a.rows[0].indent !== b.rows[0].indent) return;
            const k = a.rows[0].indent + '|' + a.n;
            if (!clashes.has(k)) clashes.set(k, new Set());
            clashes.get(k).add(a).add(b);
        }));
        // (A block read as a header printed again after a page break,
        // #955, is kept only when its header is read as a header in
        // some block, every table of its indent and cell count is under
        // that header (or header-less, with only that header's text in
        // header places), no line of that width is read as another
        // header or left in another doubted block, and every line of
        // that width is in a table. Else the block is in doubt, its
        // width beside it left unmatched: loud. All pages are judged
        // before any is put in doubt, so the order of blocks is no
        // matter.)
        const pageBad = pages.filter(P => {
            const same = (ind, w) => ind === P.indent && w === P.n;
            const hOnly = B => {
                const hs = B.filter((L, q) => L.pipeRow && !isFrame(L) && same(L.indent, L.pipeRow.cells.length) && (voids.get(L) === 'header' || headPlaces(B)[q]));
                return hs.length > 0 && hs.every(L => hText(L) === P.h);
            };
            const ok = all.some(ls => ls.some(L => L.pipeRow && voids.get(L) === 'header' && same(L.indent, L.pipeRow.cells.length) && hText(L) === P.h))
                && insts.every(a => !same(a.rows[0].indent, a.n) || a.key === `${P.indent}|${P.n}|${P.h}` || pages.some(Q => Q.block === a.block && Q.h === P.h) || (a.key === `${P.indent}|${P.n}|` && hOnly(a.block)))
                && all.every(ls => ls.every(L => !L.pipeRow || isFrame(L) || !voids.has(L) || voids.get(L) !== 'header' || !same(L.indent, L.pipeRow.cells.length) || hText(L) === P.h))
                && backW.every(b => !same(b.indent, b.n) || (b.hs.length > 0 && b.hs.every(x => x === P.h)))
                && all.every(ls => ls.every(L => !L.pipeRow || isFrame(L) || !same(L.indent, L.pipeRow.cells.length) || taken.has(L)));
            return !ok;
        });
        pageBad.forEach(P => {
            back.add(P.block);
            lone.push({ indent: P.indent, n: P.n, head: '\u0000doubt' });
        });
        // (So are a table's beside a header-only one of its indent and
        // cell count under another header.)
        insts.forEach(a => {
            if (lone.some(h => h.n === a.n && h.indent === a.rows[0].indent && !a.key.endsWith('|' + h.head))) back.add(a.block);
        });
        // (So are a numbered header's, #810, when no column's capture can
        // keep its header row off the table's lines: numberedGuard.)
        // Its header row is left unmatched too, never void: TTP reads a
        // digit in a line's text as any number, so a void "| 1 | 2 |"
        // would ignore every row of numbers.
        // So is one whose void header line would read a row of any sample
        // ("| 1 | 5 |" or "| 1 | 2 |" under "| 1 | 2 |"): that row would
        // be ignored while gate 1 passes (#819 review).
        // (Every row of a stacked one, #825 item 1.)
        const numHeads = new Set(insts.filter(t => t.numbered).flatMap(t => t.header));
        const rowsAll = all.flatMap(lines => lines.filter(L => L.pipeRow && !numHeads.has(L)));
        insts.filter(t => t.numbered && (numberedGuard(t.header, insts.filter(x => x.key === t.key).flatMap(x => x.rows)) < 0 || rowsAll.some(L => t.header.some(H => voidReads(H, L))))).forEach(t => {
            back.add(t.block);
            t.header.forEach(H => voids.delete(H));
        });
        // A numbered header's void line reads only its own text (#820):
        // TTP reads a digit in a line's text as any number, so "| 1 | 2 |"
        // would read "| 1 | 5 |" on unseen input, a row dropped while gate
        // 1 passes. {{ _start_ | _exact_ }} keeps its digits literal in
        // gottp and Python TTP; such a row is then left unmatched (loud).
        // (By text: a void line of the same text elsewhere is exact too.)
        ctx.exactVoids = new Set(insts.filter(t => t.numbered).flatMap(t => t.header).filter(H => voids.get(H) === 'header').map(H => H.indent + H.body));
        // A clash's tables are scoped when every one of them is proven and
        // no other rule left its block unmatched; else every one of them
        // is left unmatched (a block left so may hold another clash's
        // table: until nothing changes).
        const sets = [...clashes.values()].map(s => [...s]);
        const text = L => L.pipeRow.cells.map(c => c.value.replace(/\s+/g, ' ')).join('|');
        const starts = s => new Set(s.map(a => a.key + '\u0000' + text(a.header[0]))).size === new Set(s.map(a => text(a.header[0]))).size;
        const scoped = new Set(sets.filter(s => s.every(scopeProven) && starts(s)));
        for (let changed = true; changed;) {
            changed = false;
            sets.forEach(s => {
                if (scoped.has(s) && s.some(a => back.has(a.block))) scoped.delete(s);
                if (scoped.has(s) || s.every(a => back.has(a.block))) return;
                s.forEach(a => back.add(a.block));
                changed = true;
            });
        }
        scoped.forEach(s => {
            const scope = { starts: new Map() };
            s.forEach(a => {
                if (!scope.starts.has(a.key)) scope.starts.set(a.key, new Set());
                scope.starts.get(a.key).add(a.header[0]);
                a.scope = scope;
            });
        });
        // A numbered header of a shape #922 newly takes reads only its own
        // rows. A row of its indent and cell count anywhere else (its own
        // sample or another) that no table reads and that is no header
        // would be read by another line's guess on gate 1 passing (r961d:
        // "| 192.0.2.39 | up |" read by an info line), and only its cells'
        // text could tell it apart from a row read safely (r961e V1):
        // then no such header of the input is taken (fall, pipeTables), so
        // it reads as generate-core/55 read it, and those rows are in doubt
        // for a line that doesn't read each of its cells whole (strays,
        // ctx.wholes, readWhole, #965 item 14). So is a stray row of a
        // numbered header taken (r961b N2, #965 item 12), and one missing
        // its leading or trailing "|" (#965 item 10). Lines of a taken
        // one's own block it leaves unmatched are in doubt in every sample
        // (ANY_GROUP), so a template line that reads one fails gate 1: its
        // block's lines when the block is left unmatched (loud,
        // numberedGuard), and rows of its block no table reads (r961b,
        // r961c). Shapes generate-core/55 took are left as they were.
        const read = new Set(insts.filter(t => !back.has(t.block)).flatMap(t => t.rows));
        const stray = (F, L) => L.pipeRow && L.indent === F.indent && L.pipeRow.cells.length === F.n && !read.has(L) && voids.get(L) !== 'header';
        const near = (F, L) => !L.pipeRow && L.indent === F.indent && nearCells(L.raw) === F.n;
        if (fresh.some(F => all.some(ls => ls.some(L => !F.block.includes(L) && stray(F, L))))) {
            return { fall: true, strays: all.flatMap(ls => ls.filter(L => fresh.some(F => !F.block.includes(L) && (stray(F, L) || near(F, L))))) };
        }
        if (ctx.doubts) {
            const doubt = L => ctx.doubts.push({ L, g: ANY_GROUP });
            fresh.forEach(F => {
                if (F.loud || back.has(F.block)) F.block.filter(L => L.pipeRow).forEach(doubt);
                F.block.filter(L => stray(F, L)).forEach(doubt);
            });
        }
        if (ctx.wholes) {
            const heads = fresh.concat(insts.filter(t => t.numbered && t.block && t.header && t.header.length).map(t => ({ block: t.block, n: t.n, indent: t.header[0].indent })));
            all.forEach(ls => ls.forEach(L => {
                if (heads.some(F => !F.block.includes(L) && (stray(F, L) || near(F, L)))) ctx.wholes.push(L);
            }));
        }
        // (A table whose first row stands between plain "+---+" frames
        // is read with that row as a row, a header there being drawn as a
        // row on top of a page is (#918 item 2): a known limit. Its line
        // would read rows of its indent and cell count left after a blank
        // line (#965 item 11), so a line that reads one of them fails gate
        // 1: a header and rows apart from their table, or a table with no
        // header and more rows, are not told apart (W1942 G3/plf, r967a
        // MUST-FIX 3). Tables under a header's own rule are not such.)
        if (ctx.doubts && bare.length) {
            const plainTop = t => {
                const b = all.find(ls => ls.includes(t.rows[0]));
                const k = b ? b.indexOf(t.rows[0]) : -1;
                const plain = L => L && isFrame(L) && !L.pipeRow && L.raw.trim()[0] === '+' && !L.raw.includes('=');
                return k > 0 && plain(b[k - 1]) && plain(b[k + 1]) && t.rows.length > 1;
            };
            const open = insts.filter(t => !back.has(t.block) && !t.header && plainTop(t));
            bare.filter(L => open.some(t => t.n === L.pipeRow.cells.length && t.rows[0].indent === L.indent)).forEach(L => ctx.doubts.push({ L, g: ANY_GROUP }));
        }
        // (Their rows are left unmatched; frames and headers stay void.)
        back.forEach(block => block.forEach(L => first.delete(L)));
        if (taken.size === 0) {
            all.forEach(lines => lines.forEach(L => delete L.pipeRow));
            return { result: null };
        }
        return { result: { taken, first, voids } };
    }

    /**
     * scopeProven: structure proves table a's header (#920), so its group
     * may start on it and end on another same-width table's: the header
     * (rows of a's cell count only) stands at its block's start or after a
     * frame line, a header's own rule is right under it (a markdown
     * "|---|" one or a "+===+" one) and a's rows right under that, and no
     * other frame line of the table (above the header, between its rows
     * or right after them) is of that rule. Under a plain "+---+" rule a
     * header stands as a row on top of a page does (r912a M1d, M3d), and
     * a rule that frames rows as well frames a row as it does a header
     * (an every-row framed table, M2d): neither proves one. Structure
     * only, never a cell's text.
     */
    function scopeProven(a) {
        if (!a.header || !a.header.length || a.numbered || a.label) return false;
        const b = a.block;
        if (a.header.some(L => !L.pipeRow || L.pipeRow.cells.length !== a.n)) return false;
        const h0 = b.indexOf(a.header[0]);
        const hz = b.indexOf(a.header[a.header.length - 1]);
        if (h0 < 0 || hz - h0 !== a.header.length - 1 || (h0 > 0 && !isFrame(b[h0 - 1]))) return false;
        const rule = b[hz + 1];
        if (!rule || !isFrame(rule) || b[hz + 2] !== a.rows[0]) return false;
        const own = (/^\|[\s:|-]*\|$/.test(rule.raw.trim()) && rule.raw.includes('-')) || rule.raw.includes('=');
        if (!own) return false;
        const rz = b.indexOf(a.rows[a.rows.length - 1]);
        const frames = [b[h0 - 1], ...b.slice(hz + 2, rz + 2)].filter(L => L && !L.pipeRow);
        return !frames.some(L => L.raw.trim() === rule.raw.trim());
    }

    /**
     * pipeReads: the captures pipeGroup makes from a table's rows (each
     * column's pipeCapture) would read row L, cell by cell (an empty cell
     * read by any). A template line sees no column widths, so such a row
     * can't be kept off the table's lines.
     */
    function pipeReads(rows, L) {
        return L.pipeRow.cells.every((c, q) => {
            if (c.value === '') return true;
            const p = pipeCapture('x', rows.map(R => (R.pipeRow.cells[q] ? R.pipeRow.cells[q].value : '')).filter(Boolean));
            return new RegExp(`^(?:${p.type === 're' ? p.re : SIM[p.type]})$`).test(c.value);
        });
    }

    /**
     * pipeCapture is the capture part of a "|" table cell whose values are
     * vals (#600.4): a number, address or MAC when they all are one; a
     * value of words of one count in every row, each word's shape where
     * the rows agree on it ("-40 C" and "65  C": -?\d+ +[A-Za-z]+, so the
     * capture is typed, not gate 1's catch-all); else a word, or words
     * with spaces, holding no "|".
     */
    function pipeCapture(name, vals) {
        const p = { name };
        const words = vals.map(v => v.split(/ +/));
        if (words.every(w => w.length === 1)) {
            const type = colType(vals.map(tokType));
            if (['int', 'sint', 'float', 'ip', 'prefix', 'mac'].includes(type)) return Object.assign(p, { type });
            return Object.assign(p, { type: 're', re: type === 'digit' ? '[^\\s\\x7c]*\\d[^\\s\\x7c]*' : PIPE_WORD });
        }
        const w = words.length ? words[0].length : 0;
        // (Words of several counts: as many as the rows hold, so a column
        // of two- and three-word keys reads no one-word row of another
        // table.)
        if (!w || words.some(x => x.length !== w)) {
            const lo = Math.min(...words.map(x => x.length));
            const hi = Math.max(...words.map(x => x.length));
            return Object.assign(p, { type: 're', re: `${PIPE_WORD}(?: +${PIPE_WORD}){${lo - 1},${hi - 1}}` });
        }
        const shapes = [];
        for (let k = 0; k < w; k++) {
            const col = words.map(x => x[k]);
            shapes.push(col.every(x => /^-?\d+(?:\.\d+)?$/.test(x)) ? '-?\\d+(?:\\.\\d+)?' : col.every(x => /^[A-Za-z]+$/.test(x)) ? '[A-Za-z]+' : col.every(x => /\d/.test(x)) ? '[^\\s\\x7c]*\\d[^\\s\\x7c]*' : PIPE_WORD);
        }
        return Object.assign(p, { type: 're', re: shapes.join(' +') });
    }

    /**
     * voidReads: the void line of header row H (its text, a digit read as
     * any number, as TTP reads it) would read row L, cell by cell.
     */
    function voidReads(H, L) {
        const hs = H.pipeRow.cells;
        const ls = L.pipeRow.cells;
        if (hs.length !== ls.length) return false;
        return hs.every((c, q) => {
            const h = c.value;
            const v = ls[q].value;
            if (h === '' || v === '') return h === v;
            const re = h.replace(/[.*+?^${}()|[\]\\]/g, '\\$&').replace(/\d+/g, '\\d+').replace(/ +/g, ' +');
            return new RegExp(`^${re}$`).test(v);
        });
    }

    /**
     * numberedGuard is the column of a numbered header (#810) whose
     * capture keeps that header row off the table's lines: one whose
     * header cell is one word and whose capture (pipeCapture, of rows) is
     * one word of a character class (wordShape), so it can read every
     * word but that header cell (a whole-word exclude, #688). A word cell
     * ("Slot") first, as placeExcludes would take. With none (every cell
     * a number), a number column whose capture is a plain word and whose
     * values all hold a character other than a digit or "." ("up"): its
     * capture reads no number at all (PIPE_NO_NUMBER, #820), so a row of
     * numbers ("| 4 | 5 |" or "| 1 | 5 |" under "| 1 | 2 |"), header or
     * data as far as a template line can tell, is left unmatched (loud),
     * never read as data or ignored. -1 when there is none: a template
     * line sees no frames, so the header row would be read as a row.
     */
    function numberedGuard(headers, rows) {
        // (Each row of a stacked header kept off, #825 item 1: a column
        // whose cell is a word in every header row, each excluded, or a
        // number in every one.)
        const cellsOf = q => headers.map(H => (H.pipeRow.cells[q] ? H.pipeRow.cells[q].value : ''));
        const valsOf = q => rows.map(L => (L.pipeRow.cells[q] ? L.pipeRow.cells[q].value : '')).filter(Boolean);
        const ok = q => cellsOf(q).every(v => /^\S+$/.test(v)) && !!wordShape(pipeCapture('x', valsOf(q)));
        const qs = headers[0].pipeRow.cells.map((c, q) => q);
        const bare = v => /^[+-]?\d+(?:\.\d+)?$/.test(v);
        const word = qs.find(q => cellsOf(q).every(v => !bare(v)) && ok(q));
        if (word !== undefined) return word;
        const noNumber = q => pipeCapture('x', valsOf(q)).re === PIPE_WORD && valsOf(q).every(v => PIPE_NO_NUMBER_RE.test(v));
        const num = qs.find(q => cellsOf(q).every(bare) && noNumber(q));
        return num === undefined ? -1 : num;
    }

    // A "|" cell's word that is no number: it holds a character other than
    // a digit or "." (#820, numberedGuard), and is no signed number,
    // "-3" or "+1.5" (#825 item 2). A lone "-", "10-20", "+x" or "N/A" is
    // no number; "1.2.3" or "10.0.0.1", only digits and dots, is one, as
    // before. Written with "|", so in <vars> (PIPE_NO_NUMBER_VAR): "|"
    // can't be written inside re().
    const PIPE_NO_NUMBER = '(?:[^\\s\\x7c]*[^\\s\\x7c\\d.+-][^\\s\\x7c]*|[\\d.+-]+[+-][\\d.+-]*|[+-](?:\\.[\\d.]*|[\\d.]*\\.|[\\d.]*\\.[\\d.]*\\.[\\d.]*)?)';
    const PIPE_NO_NUMBER_RE = new RegExp(`^(?:${PIPE_NO_NUMBER})$`);
    const PIPE_NO_NUMBER_VAR = 'NO_NUMBER';

    /**
     * pipeGroup is the group of one "|" table (pipeTables, #600.4), built
     * where the table stands (in its section's records, buildLevel).
     *
     * - A label table (instance.label) is a line per label, the label
     *   literal text (a word of it with a digit captured as <name>_key)
     *   and its value captured and named from it: one record per instance,
     *   a list when a sample has several.
     * - Any other table is a list group: a column per cell, named from the
     *   header words over it top to bottom (col<k> where it has none),
     *   each value captured between its borders (pipeCapture); a column
     *   under a ruler of numbers is captured raw, its spaces kept. One
     *   template line per way a row's cells sit between the borders: which
     *   are empty, and which are glued to a "|" (TTP reads a space in the
     *   template as one or more). A row whose cells sit otherwise matches
     *   no line: it is left unmatched, never read a column off.
     */
    function pipeGroup(ctx, t) {
        const head = t.instances[0].header;
        const n = t.instances[0].rows[0].pipeRow.cells.length;
        const rows = t.instances.flatMap(it => it.rows);
        const cellOf = (L, k) => (L.pipeRow.cells[k] ? L.pipeRow.cells[k].value : '');
        const byShape = new Map();
        if (t.instances[0].label) {
            // One record per instance; a list when a sample has several.
            const samples = new Set(t.instances.map(it => it.rows[0].sample));
            const g = newGroup(groupName(ctx, 'info'), samples.size < t.instances.length);
            const valuesOf = new Map();
            rows.forEach(L => {
                const label = cellOf(L, 0).replace(/\s+/g, ' ');
                if (!valuesOf.has(label)) valuesOf.set(label, []);
                valuesOf.get(label).push(cellOf(L, 1));
            });
            const caps = new Map([...valuesOf].map(([label, vals]) => [label, pipeCapture(uniqueNameOnce(g, snake(label) || 'value'), vals)]));
            rows.forEach(L => {
                const [a, b] = L.pipeRow.cells;
                const label = a.value.replace(/\s+/g, ' ');
                const shape = `${L.indent}|${label}|${a.lglue ? 1 : 0}${a.rglue ? 1 : 0}${b.lglue ? 1 : 0}${b.rglue ? 1 : 0}`;
                if (!byShape.has(shape)) {
                    // (A label's word with a digit, "mac0", "[MD5]", is
                    // captured as <name>_key, its own text the pattern:
                    // gate 1 takes no digit as literal text, #519.)
                    const cap = caps.get(label);
                    const lab = label.split(' ').map((w, i) => (/\d/.test(w) ? { name: uniqueNameOnce(g, `${cap.name}_key`), type: 're', re: reLiteral(w), glue: i === 0 && a.lglue } : { lit: w, glue: i === 0 && a.lglue }));
                    const ps = [{ lit: '|' }, ...lab, { lit: '|', glue: a.rglue }, Object.assign({}, cap, { glue: b.lglue }), { lit: '|', glue: b.rglue }];
                    byShape.set(shape, { indent: L.indent, parts: ps, src: [], pipe: true });
                }
                byShape.get(shape).src.push(L);
            });
            g.lines = [...byShape.values()];
            // The record starts at the first label, when every instance
            // has the same first label; else each label line starts one
            // (a line no record is open for would be left unmatched).
            const firsts = new Set(t.instances.map(it => it.rows[0].pipeRow.cells[0].value.replace(/\s+/g, ' ')));
            if (firsts.size > 1) {
                g.list = true;
                g.lines.forEach(markStart);
            } else if (g.list && g.lines.length) markStart(g.lines[0]);
            return g;
        }
        // Column names: the header words over each column, top to bottom,
        // by where they stand (a spanning header row's cell names every
        // column under it: "Designated Root" over "Prio" and "MacAdd").
        // A column whose header cells hold no letter (a ruler of port
        // numbers over a port bitmap, "123456789012") is captured as its
        // raw text, spaces and all: its positions are its values.
        const spanOf = (L, k) => {
            const ps = L.pipeRow.layout.split(',').map(Number);
            return [ps[k], ps[k + 1]];
        };
        const bottom = head ? head.filter(L => L.pipeRow.cells.length === n).pop() : null;
        const bases = [];
        const spells = [];
        const raw = new Set();
        for (let k = 0; k < n; k++) {
            let words = [];
            if (bottom) {
                const [x, y] = spanOf(bottom, k);
                const mid = (x + y) / 2;
                head.forEach(L => {
                    const m = L.pipeRow.cells.findIndex((c, q) => {
                        const [u, v] = spanOf(L, q);
                        return u < mid && mid < v;
                    });
                    if (m >= 0 && cellOf(L, m)) words.push(cellOf(L, m));
                });
                // (A numbered header's numbers name their columns, #810:
                // "| 1 | 2 |" over rows is "n_1", "n_2".)
                // ("| -1 | -2 |" is "minus_1", "minus_2": not "1"'s
                // n_1, #825 item 1.)
                // ("| +1 | +2 |" is "plus_1", "plus_2", #922 item 1.)
                if (t.instances[0].numbered) words = words.filter(w => /[A-Za-z0-9]/.test(w)).map(w => w.replace(/^-(?=\d)/, 'minus ').replace(/^\+(?=\d)/, 'plus '));
                else {
                    if (words.length && words.every(w => /^[\d ]+$/.test(w))) raw.add(k);
                    words = words.filter(w => /[A-Za-z]/.test(w));
                }
            }
            bases.push(cellName(words) || `col${k + 1}`);
            spells.push(spellOf(words));
        }
        const names = columnNames(bases, spells);
        const g = newGroup(groupName(ctx, plural(names[0])), true);
        const parts = names.map((name, k) => (raw.has(k) ? { name: uniqueNameOnce(g, name), type: 're', re: '[^\\x7c]*' } : pipeCapture(uniqueNameOnce(g, name), rows.map(L => cellOf(L, k)).filter(Boolean))));
        // (A numbered header's row is kept off the table's lines by a
        // column that reads every word but its number, #810.)
        if (t.instances[0].numbered) {
            const heads = head.filter(L => L.pipeRow.cells.length === n);
            const q = numberedGuard(heads, rows);
            // (A number column reads no number, #820; a word column every
            // word but its header words.)
            if (q >= 0 && /^[+-]?\d+(?:\.\d+)?$/.test(cellOf(bottom, q))) parts[q].re = PIPE_NO_NUMBER;
            else if (q >= 0) heads.forEach(H => addExclude(parts[q], cellOf(H, q)));
        }
        rows.forEach(L => {
            const cs = L.pipeRow.cells;
            const shape = L.indent + '|' + cs.map((c, k) => (raw.has(k) ? 'r' : c.value === '' ? 'e' : `${c.lglue ? 1 : 0}${c.rglue ? 1 : 0}`)).join(',');
            if (!byShape.has(shape)) {
                const ps = [{ lit: '|' }];
                cs.forEach((c, k) => {
                    if (raw.has(k)) {
                        ps.push(Object.assign({}, parts[k], { glue: true }));
                        ps.push({ lit: '|', glue: true });
                        return;
                    }
                    if (c.value !== '') ps.push(Object.assign({}, parts[k], { glue: c.lglue }));
                    ps.push({ lit: '|', glue: c.value === '' ? c.text === '' : c.rglue });
                });
                byShape.set(shape, { indent: L.indent, parts: ps, src: [], pipe: true });
            }
            byShape.get(shape).src.push(L);
        });
        g.lines = [...byShape.values()];
        if (g.lines.length > 1) g.lines.forEach(markStart);
        // (Rows under a numbered header over an unaligned rule are in
        // doubt: pipeTables, #922 item 2.)
        if (ctx.doubts) t.instances.filter(it => it.unaligned).forEach(it => it.rows.forEach(L => ctx.doubts.push({ L, g })));
        // (A table scoped by its header, #920: pipeScopes.)
        if (t.instances[0].scope) g.scope = { set: t.instances[0].scope, key: t.instances[0].key };
        return g;
    }

    /**
     * pipeScopes scopes same-width "|" tables by their headers (#920):
     * each scoped table's group is put in a "_" group that starts on its
     * own header line and ends on the other tables' header lines, which
     * leave the void group (a void line and a data group's _start_ on one
     * line is a fake header). Gate 1 lets one line be one group's _start_
     * and another's _end_. A table whose group is not a top-level one, or
     * whose header's void line also stands for other lines, or that
     * reads no row line, can't be so scoped: then every table of its set is left unmatched (its row
     * lines dropped, loud), as #813 left them. Returns the groups to
     * render in place of groups.
     */
    function pipeScopes(ctx, groups) {
        const all = [];
        const walk = gs => gs.forEach(g => {
            if (g.scope) all.push(g);
            walk(g.children || []);
        });
        walk(groups);
        if (all.length === 0) return groups;
        const top = new Set(groups);
        const sets = new Map();
        all.forEach(g => {
            if (!sets.has(g.scope.set)) sets.set(g.scope.set, []);
            sets.get(g.scope.set).push(g);
        });
        const wrap = new Map();
        sets.forEach((gs, set) => {
            // The void text of each key's header lines: one text, held by
            // those lines only.
            const texts = new Map();
            const ok = gs.length === set.starts.size && new Set(gs.map(g => g.scope.key)).size === gs.length && gs.every(g => top.has(g) && g.lines.length > 0) && [...set.starts].every(([key, hs]) => {
                const ts = new Set([...hs].map(H => ctx.voidTextOf && ctx.voidTextOf.get(H)));
                const [text] = ts;
                if (ts.size !== 1 || !text || !ctx.voids.has(text) || !/ \{\{ _start_ \}\}$/.test(text)) return false;
                if (ctx.voidLines.some(L => ctx.voidTextOf.get(L) === text && !hs.has(L))) return false;
                texts.set(key, text);
                return true;
            });
            if (!ok) {
                gs.forEach(g => {
                    g.lines = [];
                    delete g.scope;
                });
                return;
            }
            texts.forEach(text => ctx.voids.delete(text));
            gs.forEach(g => {
                const own = texts.get(g.scope.key);
                const ends = [...texts].filter(([key]) => key !== g.scope.key).map(([, text]) => text.replace(/ \{\{ _start_ \}\}$/, ' {{ _end_ }}'));
                wrap.set(g, [own, ...ends]);
            });
        });
        return groups.map(g => (wrap.has(g) ? { name: '_', list: false, lines: [], raw: wrap.get(g), children: [g] } : g));
    }

    const pipeRes = new WeakMap();
    /**
     * pipeMatch is simMatch for a "|" table's line (pipeGroup): its line
     * regex as TTP builds it, a space in the template one or more spaces.
     * Returns each variable's captured text in order, or null.
     */
    function pipeMatch(tl, raw) {
        let c = pipeRes.get(tl);
        if (!c || c.of !== tl.parts) {
            const esc = x => x.replace(/[.*+?^${}()|[\]\\/]/g, '\\$&');
            let src = '^' + esc(tl.indent);
            tl.parts.forEach((p, k) => {
                if (k > 0 && !p.glue) src += '[ \\t]+';
                if (p.lit !== undefined) src += esc(p.lit);
                else src += `(${p.type === 're' ? p.re : SIM[p.type]})`;
            });
            c = { of: tl.parts, re: new RegExp(src + '$') };
            pipeRes.set(tl, c);
        }
        const m = c.re.exec(raw.replace(/\s+$/, ''));
        return m ? m.slice(1) : null;
    }

    // ------------------------------------------------ code columns (#605)

    /**
     * legendKeys is every key the samples' legend lines (markLegends) give,
     * of three characters at most, and each word of a two-word key ("B E -
     * eBGP"): the codes a code column's rows are led by.
     */
    function legendKeys(all) {
        const keys = new Set();
        all.forEach(lines => lines.forEach(L => {
            if (!L.legend) return;
            legendPairs(L.raw).forEach(p => {
                if (p.key.length <= 3) keys.add(p.key);
            });
            const re = new RegExp(TWO_KEYS.source, 'g');
            let m;
            while ((m = re.exec(L.raw))) {
                [m[1], m[2]].forEach(w => w.length <= 3 && keys.add(w));
                re.lastIndex = m.index + m[0].length;
            }
        }));
        return keys;
    }

    // A two-word key and its "-" (as TWO_WORD_KEY finds one), both words kept.
    const TWO_KEYS = /(?:^[ \t]*(?:[A-Za-z][A-Za-z0-9 _]*:[ \t]+)?|[,;][ \t]*|[ \t]{2,})([^\s,;:]{1,3}) ([^\s,;:-][^\s,;:]{0,2})[ \t]+-[ \t]+/;

    /** madeOf: word is one or more of keys run together ("O*E2" is O, *, E2), four characters at most. */
    function madeOf(word, keys) {
        if (word.length > 4) return false;
        const can = [true];
        for (let i = 1; i <= word.length; i++) {
            can[i] = false;
            for (let k = 1; k <= 3 && k <= i && !can[i]; k++) can[i] = can[i - k] && keys.has(word.slice(i - k, i));
        }
        return can[word.length];
    }

    /**
     * codeLength is how many words lead row L as its code (#605): its
     * first word made of legend keys (madeOf), and the next too when it is
     * three spaces at most after it and is made of keys ("O IA", "B E",
     * "i L2", "O   E2"), when
     * a word with a digit follows the code (the row's first value). 0 when
     * L is no such row.
     */
    function codeLength(L, keys) {
        if (L.kind !== 'data' || L.kv || L.pkv || L.eq || L.legend || L.tokens.length < 2 || UNSAFE.test(L.raw)) return 0;
        const t = L.tokens;
        if (!madeOf(t[0].text, keys)) return 0;
        if (t.length >= 3 && t[1].start - t[0].end <= 3 && t[1].text.length <= 3 && madeOf(t[1].text, keys) && /\d/.test(t[2].text)) return 2;
        return /\d/.test(t[1].text) ? 1 : 0;
    }

    /**
     * codeTable reads a code column (#605): rows led by a code made of the
     * legend's keys (codeLength), which may be one or two words of any
     * width ("C", "S*", "O IA", "O*E2"), the rows otherwise of a few
     * shapes. Every such row at the rows' indent, in every sample, is one
     * list group's record: a line per shape of the words after the code
     * (codeLines: the words with no digit literal, each value by its kind
     * and the text glued around it), the code one capture of the legend keys'
     * characters (one word, or two one space apart) that reads the legend
     * (addLookups). A row's lines right under it, deeper than its first
     * value (next hops: "[110/2] via …" under "O 203.0.113.4/30"), are
     * records of a child list group. Lines among the rows, deeper than
     * them, that are neither ("10.0.0.0/8 is variably subnetted, 2
     * subnets, 2 masks": a summary over the rows after it) are records of
     * a flat list group of their own (network, prefix_length, subnets,
     * masks), never fields of another record. Rows under a header line aligned
     * with them are left to the table the header slices. Needs two rows or
     * more. Returns
     * {group, taken: the lines it reads, first: its first row, extra:
     * [{group, first}] the summaries' group}, or null.
     */
    function codeTable(ctx, all) {
        const keys = legendKeys(all);
        if (keys.size < 2) return null;
        const rows = new Map(); // row → its code length
        const indents = new Map();
        all.forEach(lines => lines.forEach(L => {
            const n = codeLength(L, keys);
            if (n === 0) return;
            rows.set(L, n);
            indents.set(L.indent, (indents.get(L.indent) || 0) + 1);
        }));
        if (rows.size < 2) return null;
        const indent = [...indents].sort((a, b) => b[1] - a[1])[0][0];
        [...rows.keys()].forEach(L => L.indent !== indent && rows.delete(L));
        // A row whose destination is a host name with no digit ("S  SERVER
        // 255.255.255.255 [1/0] via …", #605 review 2) is a row too, when
        // the words after its name have the shape of a row's after its
        // first value.
        // (Its last word any value: ", inside" as ", outside".)
        const tail = (toks, from) => toks.slice(from).map((t, k, a) => (/\d/.test(t.text) || k === a.length - 1 ? '#' : t.text)).join(' ');
        const tails = new Set([...rows.keys()].map(L => tail(L.tokens, rows.get(L) + 1)));
        all.forEach(lines => lines.forEach(L => {
            const t = L.tokens;
            if (rows.has(L) || L.indent !== indent || L.kind !== 'data' || L.kv || L.pkv || L.eq || L.legend || t.length < 3 || UNSAFE.test(L.raw)) return;
            if (!madeOf(t[0].text, keys) || /\d/.test(t[1].text) || !/^[A-Za-z][\w.-]*$/.test(t[1].text) || !/\d/.test(t[2].text)) return;
            if (tails.has(tail(t, 2))) rows.set(L, 1);
        }));
        if (rows.size < 2) return null;
        // Rows under a header ("Network  Next Hop  Metric …" over BGP's
        // status codes, or a line over a rule line over them) are a table
        // the header slices: not a code column.
        const headed = all.some(lines => lines.some((L, i) => {
            if (!rows.has(L)) return false;
            let k = i - 1;
            while (k >= 0 && lines[k].kind === 'sep') k--;
            const H = lines[k];
            // (Its words over the rows' cells, or a rule line under it.)
            return H && !rows.has(H) && H.kind === 'text' && H.tokens.length >= 2 && (alignedCount(H, L) >= 2 || k < i - 1);
        }));
        if (headed) return null;
        const taken = new Set(rows.keys());
        // A next-hop line holds an address, or a word the rows hold as
        // text ("via"): not a comment under a route ("Comment-Network-1").
        const rowWords = new Set([...rows.keys()].flatMap(L => L.tokens.slice(rows.get(L)).map(t => t.text).filter(w => !/\d/.test(w) && isAnchor(w))));
        const hopLike = L => L.tokens.some(t => {
            const c = affixOf(t.text).core;
            return IPV4.test(c) || PREFIX4.test(c) || isIPv6(c) || rowWords.has(t.text);
        });
        const under = new Map(); // row → its next-hop lines
        const voided = [];
        // Next-hop lines: right under a row (or under one of its own),
        // deeper than its first value, led by no address (a new row's),
        // and next hops by their words (hopLike), or led by the word that
        // leads one that is ("via Null0, receive" beside "via 2001:db8::1,
        // Vlan1", #605 review 2).
        const nextHops = ok => all.forEach(lines => {
            let row = null;
            lines.forEach((L, i) => {
                if (rows.has(L)) {
                    row = L;
                    if (ok) under.set(L, []);
                    else under.set(L, under.get(L) || []);
                    return;
                }
                const prev = lines[i - 1];
                const t0 = L.tokens[0];
                if (row && prev && (prev === row || under.get(row).includes(prev) || (notes.get(row) || []).includes(prev)) && (L.kind === 'data' || L.kind === 'text') && !L.legend &&
                    L.indent.length > row.tokens[rows.get(row)].start && !/^(?:ip|prefix)$/.test(tokType(t0.text))) {
                    if (L.kind === 'data' && (!ok || ok(L))) under.get(row).push(L);
                    else if (ok) {
                        // Any other line under a route, one value of words
                        // with no gap ("Comment-Network-1", "default"): its
                        // note, kept with it (#605 review 2).
                        if (L.tokens.length !== 1) return void (row = null);
                        if (!notes.has(row)) notes.set(row, []);
                        notes.get(row).push(L);
                    }
                    return;
                }
                row = null;
            });
        });
        const notes = new Map(); // row → its other lines (one word each)
        nextHops(null);
        const leads = new Set([...under.values()].flat().filter(hopLike).map(L => L.tokens[0].text));
        under.clear();
        nextHops(L => hopLike(L) || leads.has(L.tokens[0].text));
        [...under.values()].flat().concat([...notes.values()].flat()).forEach(L => taken.add(L));
        all.forEach(lines => {
            // Summary lines: deeper than the rows, in a run of lines (no
            // blank line between) that holds a row.
            let run = [];
            const end = () => {
                if (run.some(L => rows.has(L))) {
                    run.forEach(L => {
                        // (A summary is led by a network: "10.0.0.0/8 is
                        // variably subnetted, …", never a comment.)
                        const c = affixOf(L.tokens[0].text).core;
                        if (!taken.has(L) && L.kind === 'data' && !L.legend && L.indent.length > indent.length && (IPV4.test(c) || PREFIX4.test(c) || isIPv6(c.replace(/\/\d+$/, '')))) voided.push(L);
                    });
                }
                run = [];
            };
            lines.forEach(L => (L.kind === 'blank' ? end() : run.push(L)));
            end();
        });
        voided.forEach(L => taken.add(L));
        const restOf = L => L.tokens.slice(rows.get(L) || 0);
        const lead = [...rows.keys()][0];
        // Routes when most rows' first value is an address or prefix (a
        // host name may stand for one: "S  Server1 255.255.255.255 …").
        const addr = L => {
            const c = affixOf(restOf(L)[0].text).core;
            return /^(?:ip|prefix)$/.test(tokType(c)) || isIPv6(c.replace(/\/\d+$/, ''));
        };
        const isRoute = [...rows.keys()].filter(addr).length * 2 > rows.size;
        const g = newGroup(groupName(ctx, isRoute ? 'routes' : 'rows'), true);
        const chars = new Set([...keys].join(''));
        const cls = `[${[...chars].sort().map(c => c.replace(/[\]\\^-]/g, '\\$&')).join('')}]`;
        const codeRe = `${cls}{1,4}(?: +${cls}{1,3})?`;
        const code = { name: uniqueName(g, isRoute ? 'protocol' : 'code'), type: 're', re: codeRe, span: true, code: true, start: true };
        g.lines = codeLines(g, [...rows.keys()], restOf, code, { first: isRoute ? 'prefix' : 'value', route: isRoute });
        const hops = [...under.values()].flat();
        if (hops.length) {
            const c = newGroup(groupName(ctx, isRoute ? 'nexthops' : 'entries'), true);
            c.lines = codeLines(c, hops, L => L.tokens, null, { route: isRoute });
            g.children.push(c);
        }
        const others = [...notes.values()].flat();
        if (others.length) {
            const c = newGroup(groupName(ctx, isRoute ? 'comments' : 'notes'), true);
            const word = Object.assign(capturePart(others.map(L => L.tokens[0])), { name: uniqueNameOnce(c, isRoute ? 'comment' : 'note'), start: true });
            const at = [...new Set(others.map(L => L.indent))];
            c.lines = at.map(ind => ({ indent: ind, parts: [Object.assign({}, word)], src: others.filter(L => L.indent === ind) }));
            g.children.push(c);
        }
        // Summary lines (#605 review): a flat list of their own, so a
        // summary's mask reaches the output ("4.0.0.0/16 is subnetted"
        // over "4.4.0.0 [110/20] …"); a parent record would drop the rows
        // before the first summary.
        const extra = [];
        if (voided.length) {
            const sg = newGroup(groupName(ctx, 'summaries'), true);
            sg.lines = codeLines(sg, voided, L => L.tokens, null, { split: true, counter: true });
            extra.push({ group: sg, first: voided[0] });
        }
        return { group: g, taken, first: lead, extra };
    }

    /**
     * codeLines is a line per shape of lines' words (restOf: the words
     * after the code), each led by a copy of code (none for null). A word
     * with no digit, the same on every line of a shape, is literal; any
     * other is captured, named by its kind (#605): the first value a
     * prefix (an address or prefix), "[a/b]" two glued numbers
     * (distance/metric), an address after "via" the nexthop, a duration
     * or clock the age, an interface name the interface; else by the word
     * before it. A name is the same on every line, and each line's first
     * capture starts a record.
     */
    function codeLines(g, lines, restOf, code, opts = {}) {
        const PAIR = /^\[(\d+)\/(\d+)\](,?)$/;
        // A value's kind in a shape: an address, "[a/b]", an age, an
        // interface, another value with a digit.
        const kind = v => {
            if (PAIR.test(v)) return 'p';
            const c = affixOf(v).core;
            if (IPV4.test(c) || PREFIX4.test(c)) return 'a';
            if (CLOCK.test(c) || DURATION.test(c)) return 't';
            return ifName(c) ? 'i' : 'd';
        };
        // (The first value is one column whatever its kind, when the
        // group names it: a route's destination is an address or a name.)
        const shape = L => restOf(L).map((t, j) => (/\d/.test(t.text) || UNSAFE.test(t.text) || (j === 0 && opts.first) ? `#${j === 0 && opts.first ? 'v' : kind(t.text)}|${affixOf(t.text).pre}|${affixOf(t.text).suf}` : t.text));
        const shapes = new Map();
        lines.forEach(L => {
            const k = L.indent + '\u0000' + shape(L).join(' ');
            if (!shapes.has(k)) shapes.set(k, { words: shape(L), indent: L.indent, lines: [] });
            shapes.get(k).lines.push(L);
        });
        // Shapes that differ in one word with no digit, both with another
        // word of letters, are one line with that word captured ("(AMB),"
        // and "(BLU)," after an address).
        const list = [...shapes.values()];
        for (let a = 0; a < list.length; a++) {
            for (let b = a + 1; b < list.length; b++) {
                const x = list[a];
                const y = list[b];
                if (!x || !y || x.indent !== y.indent || x.words.length !== y.words.length) continue;
                const diff = x.words.map((w, k) => k).filter(k => x.words[k] !== y.words[k]);
                // (A word, or a word slot an earlier merge made: "inside"
                // joins "outside" and "routing" there.)
                const wordy = w => !w.startsWith('#') || w === '#';
                const plain = k => wordy(x.words[k]) && wordy(y.words[k]);
                if (diff.length !== 1 || !plain(diff[0]) || !x.words.some((w, k) => k !== diff[0] && isAnchor(w) && !w.startsWith('#'))) continue;
                x.lines.push(...y.lines);
                x.words = x.words.map((w, k) => (k === diff[0] ? '#' : w));
                list[b] = null;
                b = a;
            }
        }
        const out = [];
        list.filter(Boolean).forEach(({ lines: ls }) => {
            const parts = code ? [Object.assign({}, code)] : [];
            const names = new Set(code ? [code.name] : []);
            const name = want => {
                let n = want;
                for (let k = 2; names.has(n); k++) n = `${want}_${k}`;
                names.add(n);
                uniqueNameOnce(g, n);
                return n;
            };
            const n = restOf(ls[0]).length;
            for (let j = 0; j < n; j++) {
                const toks = ls.map(L => restOf(L)[j]);
                const vals = toks.map(t => t.text);
                // A route's last word after a "," (", outside"): its
                // interface, by its name, though every row has the same.
                const before = parts[parts.length - 1];
                // (After a value and its ",", or a state word's: "connected,".)
                const afterComma = before && (before.lit !== undefined ? /,$/.test(before.lit) && VALUE_WORDS.has(before.lit.slice(0, -1).toLowerCase()) : /,$/.test(before.suffix || ''));
                const iface = opts.route && j === n - 1 && j > 0 && afterComma && !names.has('interface') && !vals.some(v => /\d/.test(v) || UNSAFE.test(v) || / /.test(v));
                if (!iface && !/\d/.test(vals[0]) && !UNSAFE.test(vals[0]) && vals.every(v => v === vals[0])) {
                    parts.push({ lit: vals[0] });
                    continue;
                }
                // A prefix split at its "/" (opts.split): the network and its
                // length, two glued captures.
                if (opts.split && vals.every(v => PREFIX4.test(v))) {
                    parts.push({ name: name(j === 0 ? 'network' : 'prefix'), type: 'ip', suffix: '/' });
                    parts.push({ name: name('prefix_length'), type: 'int', glue: true });
                    continue;
                }
                if (vals.every(v => PAIR.test(v))) {
                    const comma = PAIR.exec(vals[0])[3];
                    if (vals.every(v => PAIR.exec(v)[3] === comma)) {
                        parts.push({ name: name('distance'), type: 'int', prefix: '[', suffix: '/' });
                        parts.push({ name: name('metric'), type: 'int', suffix: `]${comma}`, glue: true });
                        continue;
                    }
                }
                const part = capturePart(toks);
                const bare = toks.map(t => affixOf(t.text).core);
                const kind = typeName(bare);
                const prev = parts.length && parts[parts.length - 1].lit !== undefined ? parts[parts.length - 1].lit : '';
                // The nearest word before it that names something ("FD is
                // {{ x }}": fd), else the word after it (", {{ x }}
                // successors": successors).
                const label = () => {
                    for (let b = parts.length - 1; b >= 0 && parts[b].lit !== undefined; b--) {
                        const w = snake(nameWord(parts[b]));
                        if (w && !STOPWORDS.has(w)) return w;
                    }
                    // (Not a word that labels the value after it: ", cost 0".)
                    const after = restOf(ls[0])[j + 1];
                    const then = restOf(ls[0])[j + 2];
                    const w = after && !/\d/.test(after.text) && !(then && /\d/.test(then.text)) ? snake(nameWord({ lit: after.text })) : '';
                    return w && !STOPWORDS.has(w) ? w : '';
                };
                let want;
                if (j === 0 && opts.first) want = opts.first;
                else if (j === 0 && (kind === 'ip' || kind === 'prefix' || bare.every(v => IPV4.test(v) || PREFIX4.test(v)))) want = 'prefix';
                else if (/^via$/i.test(prev) && (kind === 'ip' || part.type === 'ip')) want = 'nexthop';
                // (In a route table, ntc's name and the meaning: how long
                // the route has been up, #597.8.)
                else if (kind === 'age' || bare.every(v => CLOCK.test(v) || DURATION.test(v))) want = opts.route ? 'uptime' : 'age';
                else if (kind === 'interface' || bare.every(ifName)) want = 'interface';
                else if (iface) want = 'interface';
                // A count named by the word after it ("2 subnets", "2 masks",
                // opts.counter).
                else if (opts.counter && /^\d+$/.test(bare[0]) && restOf(ls[0])[j + 1] && !/\d/.test(restOf(ls[0])[j + 1].text)) want = snake(nameWord({ lit: restOf(ls[0])[j + 1].text })) || label() || 'value';
                else want = kind || label() || 'value';
                // An age or an interface takes its kind's shape: a line of
                // one never reads the other's row of its word count.
                if (!part.span && part.type === 'digit' && (want === 'age' || want === 'uptime')) Object.assign(part, { type: 're', re: AGE_RE });
                if (!part.span && part.type === 'digit' && want === 'interface') Object.assign(part, { type: 're', re: IFACE_RE });
                parts.push(Object.assign(part, { name: name(want) }));
            }
            const first = parts.find(isVar);
            if (first) first.start = true;
            out.push({ indent: ls[0].indent, parts, src: ls });
        });
        // One name, one column (#605 review): a capture named for no label
        // (value, value_2) takes the name a capture of another line has
        // between the same neighbours (the literal text or capture name
        // before and after it), when its own line has no such name.
        const generic = p => /^value(?:_\d+)?$/.test(p.name);
        const around = (tl, k) => {
            const side = q => (!q ? '$' : q.lit !== undefined ? q.lit : `{${q.name}}`);
            return `${side(tl.parts[k - 1])}|${side(tl.parts[k + 1])}`;
        };
        const named = new Map();
        out.forEach(tl => tl.parts.forEach((p, k) => {
            if (isVar(p) && !generic(p) && !p.code) named.set(around(tl, k), p.name);
        }));
        out.forEach(tl => tl.parts.forEach((p, k) => {
            const want = isVar(p) && generic(p) && named.get(around(tl, k));
            if (want && !tl.parts.some(q => isVar(q) && q.name === want)) p.name = want;
        }));
        return out;
    }

    // A code column's age (a clock or a duration: "00:08:09", "1d18h",
    // "2w0d") and interface name (#605): led by a digit, or by letters.
    const AGE_RE = '\\d[\\d:.ywdhms]*';
    const IFACE_RE = '[A-Za-z][A-Za-z-]*\\d\\S*';

    /**
     * placeGroup puts group g among the top-level groups where its first
     * line (first) comes in the samples: before the first group whose
     * lines start later.
     */
    function placeGroup(groups, g, first, all) {
        const order = new Map();
        all.forEach((lines, si) => lines.forEach(L => order.set(L, si * 1e6 + L.index)));
        const at = x => {
            let m = Infinity;
            const walk = y => {
                y.lines.forEach(tl => (tl.src || []).forEach(L => (m = Math.min(m, order.has(L) ? order.get(L) : Infinity))));
                y.children.forEach(walk);
            };
            walk(x);
            return m;
        };
        const mine = order.get(first);
        const k = groups.findIndex(x => at(x) > mine);
        if (k < 0) groups.push(g);
        else groups.splice(k, 0, g);
    }

    /**
     * markLabelValues marks label lines whose value isn't the same text
     * everywhere their label is, at their indent, in every sample
     * (L.labelVaries): such a value is no table header (#515).
     */
    function markLabelValues(all) {
        const values = new Map();
        const key = L => `${L.indent}|${colonLabel(L)}`;
        const labelled = all.flat().filter(L => L.kind !== 'blank' && colonAt(L) >= 0);
        labelled.forEach(L => {
            const k = key(L);
            if (!values.has(k)) values.set(k, new Set());
            values.get(k).add(L.raw.slice(colonAt(L) + 1).trim().replace(/\s+/g, ' '));
        });
        labelled.forEach(L => {
            if (values.get(key(L)).size > 1) L.labelVaries = true;
        });
    }

    /**
     * promoteText makes a line with no digit data, not a header or banner,
     * when its first word also leads a data line at the same indent, or when
     * what follows that word differs between its occurrences (a value, such
     * as " description uplink to core"). Lines that are the same everywhere
     * stay ignorable text.
     */
    function promoteText(all) {
        const key = L => `${L.indent}|${L.tokens[0].text}`;
        // A line whose words differ between its occurrences in one sample
        // (same first word, same indent) holds values (#518): it is data,
        // not a header over the line below it ("Encapsulation ARPA,
        // loopback not set" over "5 minute input rate …"), nor a stacked
        // header line. Two such lines are one line with values when they
        // have the same word count and at least half their words in the
        // same places, or "<label> is <value>" ("type is 10Gbase-SR", "type
        // is Fabric Extender Transceiver"). Tables led by
        // one word ("Mod Card Type …", "Mod MAC Address …") have headers of
        // their own, and a header can differ between samples (its widths, a
        // column renamed in another version).
        const alike = (a, b) => {
            const x = a.split(' ');
            const y = b.split(' ');
            return (x.length === y.length && 2 * x.filter((w, k) => w === y[k]).length >= x.length) || (x.length >= 3 && y.length >= 3 && x[1] === y[1] && /^(?:is|are|was|=)$/.test(x[1]));
        };
        // A line directly over a dashed separator is a header ("VLAN Name
        // Status Ports" and "VLAN Type SAID MTU …" in one sample, or
        // huawei's "Port-type Port-ID …" headers): it keeps that role, and
        // neither varies nor makes another line vary.
        // Two digit-free lines that each head aligned rows (past
        // separators) are not alike either ("Port Name Status Vlan" and
        // "Port Name Speed Duplex", each over its rows): three or more
        // words, each starting or ending where a word of the row below
        // does, no ":" and no word glued to "," or ";" in the line or the
        // row (not "[VRF: DMZ]", "description test one" over "service
        // tcp …", "Encapsulation ARPA, loopback not set").
        const sentence = X => X.tokens.some(t => /[,;]$/.test(t.text));
        // A line with a digit right over a rule line of two or more runs
        // ("-", "~" or "="), each of its words wholly inside one run and
        // a word over each run, not after a data line, and over a row
        // aligned with it, is a header whose runs mark its columns
        // ("Vlan  Up/Down State  Mode  Vlan7" over "------  ----  ----
        // -----"), as a digit-free one is: never a row whose values are
        // the words of the rows under it, cut apart (#1009).
        all.forEach(lines => lines.forEach((L, i) => {
            if (L.kind !== 'data' || L.kv || L.eq || L.legend || L.pairs || L.pkv || L.tokens.length < 2 || sentence(L)) return;
            const S = lines[i + 1];
            if (!S || S.kind !== 'sep' || S.tokens.length < 2 || !S.tokens.every(t => /^(?:-+|~+|=+)$/.test(t.text))) return;
            const P = lines[i - 1];
            if (P && P.kind === 'data') return;
            const inside = (t, r) => t.start >= r.start && t.end <= r.end;
            if (!L.tokens.every(t => S.tokens.filter(r => inside(t, r)).length === 1) || !S.tokens.every(r => L.tokens.some(t => inside(t, r)))) return;
            // (One header cell per run: its words one space apart.)
            if (!S.tokens.every(r => L.tokens.filter(t => inside(t, r)).every((t, k, ws) => k === 0 || t.start - ws[k - 1].end === 1))) return;
            const R = lines[i + 2];
            if (!R || (R.kind !== 'data' && R.kind !== 'text') || R.kv || R.legend || R.tokens.length < 2 || !aligned(L, R)) return;
            // (Only where a row under it holds two words wholly inside one
            // run: a value the run marks as one, which a headerless
            // reading cuts apart. Rows of one word a run read as before.)
            let two = false;
            for (let k = i + 2; k < lines.length && !two; k++) {
                const X = lines[k];
                if ((X.kind !== 'data' && X.kind !== 'text') || (lines[k + 1] && lines[k + 1].kind === 'sep')) break;
                two = S.tokens.some(r => X.tokens.filter(t => inside(t, r)).length >= 2);
            }
            if (!two) return;
            L.kind = 'text';
            L.ruledHeader = true;
        }));
        all.forEach(lines => lines.forEach((L, i) => {
            // A sentence names no columns (#518): structure() reads no
            // table under it.
            if (L.kind === 'text' && sentence(L)) L.notHeader = true;
            if (L.kind === 'text' && lines[i + 1] && lines[i + 1].kind === 'sep' && /-{3}|={3}/.test(lines[i + 1].body)) L.overSep = true;
            if (L.kind === 'text' && L.tokens.length >= 3 && !sentence(L) && !L.body.includes(':')) {
                let j = i + 1;
                while (j < lines.length && lines[j].kind === 'sep') j++;
                const R = lines[j];
                // (A bare "#" after a word is that word's, over its value
                // or not, #818: "Name Port # Vlan" heads its rows.)
                const own = L.tokens.filter((t, k) => !(k > 0 && bareMark(t.text)));
                if (R && R.kind === 'data' && !R.kv && R.tokens.length >= own.length && !sentence(R) && alignedCount({ tokens: own }, R) === own.length) L.overRows = true;
            }
        }));
        const inSample = new Set();
        all.forEach(lines => {
            const seen = new Map();
            lines.forEach(L => {
                if (L.kind !== 'text' || L.legend || L.emptyLabel || L.tokens.length < 2 || L.overSep) return;
                const b = L.body.replace(/\s+/g, ' ');
                if (!seen.has(key(L))) seen.set(key(L), new Map());
                const prior = seen.get(key(L));
                if (!prior.has(b) && [...prior].some(([o, rows]) => !(rows && L.overRows) && alike(o, b))) inSample.add(key(L));
                if (prior.size < 8) prior.set(b, (prior.get(b) !== false) && !!L.overRows);
            });
        });
        const variesInSample = L => !L.overSep && L.tokens.length >= 2 && isAnchor(L.tokens[0].text) && inSample.has(key(L));
        // Headers: two or more words, and the next line (past separators)
        // has two or more words starting or ending where the header's do.
        // The aligned lines under a header are rows, even with no digit.
        const headers = new Set();
        // Stacked headers first, before any line is promoted: their lines
        // stay text (void lines), and structure() reads them from the top
        // line's stack. A line promoteText would make data (its body
        // varies) is no stacked header line.
        const textAll = textBodies(all);
        all.forEach(lines => {
            for (let i = 0; i < lines.length; i++) {
                const st = findStack(lines, i, textAll, variesInSample);
                if (!st) continue;
                lines[i].stack = st;
                st.headers.forEach(h => headers.add(h));
                i += st.span - 1;
            }
        });
        // How often each digit-free line occurs, in every sample, and the
        // lines right after it (secondHeader: a header recurs over other
        // rows; a data row recurs with the same rows after it).
        const recurring = new Map();
        all.forEach(lines => lines.forEach((L, i) => {
            if (L.kind !== 'text') return;
            const k = headerBody(L);
            if (!recurring.has(k)) recurring.set(k, { n: 0, next: new Set() });
            const x = recurring.get(k);
            x.n++;
            x.next.add(lines[i + 1] ? lines[i + 1].body : '');
        }));
        // A line led by the two words of a data line at its indent (not a
        // label line) is that statement with a value that has no digit
        // ("Line speed unknown" and "Line speed 1000000 kbps", #518): data,
        // not a header. (Neither line is over a dashed separator: a header
        // in another sample may have a digit, "PMIPv6 Mobility".)
        const lead2 = L => `${L.indent}|${L.tokens[0].text} ${L.tokens[1].text}`;
        const stmtLeads = new Set();
        all.forEach(lines => lines.forEach((L, i) => {
            const overDashes = lines[i + 1] && lines[i + 1].kind === 'sep' && /-{3}|={3}/.test(lines[i + 1].body);
            if (L.kind === 'data' && !L.kv && !L.eq && !L.legend && !overDashes && L.tokens.length >= 3 && isAnchor(L.tokens[0].text) && isAnchor(L.tokens[1].text)) stmtLeads.add(lead2(L));
        }));
        all.forEach(lines => {
            for (let i = 0; i < lines.length; i++) {
                const H = lines[i];
                if (H.kind !== 'text' || H.legend || H.emptyLabel || H.tokens.length < 2 || headers.has(H)) continue;
                if (!H.overSep && !H.overRows && H.tokens.length >= 3 && stmtLeads.has(lead2(H))) {
                    H.notHeader = true;
                    continue;
                }
                let j = i + 1;
                while (j < lines.length && lines[j].kind === 'sep') j++;
                // (Lines led by the header's own word are its records', as
                // "ip-info interface wan-br" over "ip-info mtu 9216".)
                if (variesInSample(H) && !(lines[j] && lines[j].tokens.length && lines[j].tokens[0].text === H.tokens[0].text)) {
                    H.notHeader = true;
                    continue;
                }
                // A line in a run of its own shape, after a data line or
                // one that varies ("user-version  3", "user-group
                // ReadWrite", then "auth-protocol sha"), is one more line of
                // the run, not a header over the rest, and data (#518).
                // Also past the deeper lines under the row before
                // ("system  Up  Up/Up  Network system" after "to-core-1
                // Up  Down/Up  IES  lag-21:300" and its address lines).
                const P = runBefore(lines, i);
                if (P && !H.nextHeader && P.indent === H.indent && P.tokens.length === H.tokens.length && (P.kind === 'data' || P.notHeader || (P.kind === 'text' && variesInSample(P))) && !P.kv && sameStarts(P, H)) {
                    // A row of that run: data ("SCALABLE_SERVICES_PKG  No  -
                    // Unused  -" under "VDC_LICENSES  No  0  Unused  -").
                    H.notHeader = true;
                    H.kind = 'data';
                    // Its first word is a value in the place of the run's
                    // first value: it is keyed as that row is (stmtKey).
                    const P0 = P.tokens[0];
                    if ((/\d/.test(P0.text) || (P.vtokens[0] && P.vtokens[0].span)) && P0.text !== H.tokens[0].text) H.rowOf = P;
                    continue;
                }
                const isRow = R => R && (R.kind === 'text' || R.kind === 'data') && !R.legend && !R.kv && R.tokens.length >= 2 && aligned(H, R);
                // A sentence (a word glued to "," or ";") names no columns
                // ("Auto-duplex, Auto-speed, media type is unknown", #518).
                if (!isRow(lines[j]) || sentence(H)) continue;
                headers.add(H);
                // (Past a row of one word, its other cells empty, between
                // two rows: loneRow, #593. tableRows reads it.)
                const j0 = j;
                const lone = k => k > j0 && loneRow(lines[k], H, lines[k - 1], lines[k + 1]) && isRow(lines[k + 1]);
                for (; isRow(lines[j]) || lone(j); j++) {
                    // (A second header among the rows ends them, #557 1c:
                    // secondHeader.)
                    if (j > j0 && secondHeader(lines, H, j0, j, recurring)) {
                        lines[j].nextHeader = true;
                        break;
                    }
                    if (lines[j].tokens.length >= 2) lines[j].kind = 'data';
                }
            }
        });
        // A header over its rows in one place is a header where other data
        // lines come between it and its rows (#513: "fc2/1 is up    Port
        // mode is NP" lines under "Port  Name  Status …", then its rows):
        // H.rowsFrom is its first row. Up to 16 lines may come between,
        // none blank, each with at most half as many cells (chunks two
        // spaces apart) as the header has: rows a column off are its rows.
        const headerText = H => `${H.indent}|${H.body.replace(/\s+/g, ' ')}`;
        // (Column names: two or more cells, no dot leader.)
        const known = new Set([...headers].filter(H => H.kind === 'text' && headerCells(H).length >= 2 && !/\.{3}/.test(H.body)).map(headerText));
        all.forEach(lines => {
            for (let i = 0; i < lines.length; i++) {
                const H = lines[i];
                if (H.kind !== 'text' || H.legend || H.emptyLabel || H.tokens.length < 2 || headers.has(H) || !known.has(headerText(H))) continue;
                let j = i + 1;
                while (j < lines.length && lines[j].kind === 'sep') j++;
                const isRow = R => R && R.kind === 'data' && !R.legend && !R.kv && R.tokens.length >= 2 && R.indent === H.indent && aligned(H, R);
                const n = headerCells(H).length;
                for (let k = j; k < lines.length && k <= j + 16 && lines[k].kind === 'data'; k++) {
                    if (!isRow(lines[k])) {
                        if (chunksOf(lines[k]).length * 2 > n) break;
                        continue;
                    }
                    headers.add(H);
                    H.notHeader = false;
                    // (One-word rows only between, as tableRows reads them
                    // before a table's first row, loneRow: they are its
                    // lead rows, read as in a sample with no other, never
                    // lines on their own between the header and its rows,
                    // where they lost their mark and went into "info",
                    // review r938b.)
                    if (!lines.slice(j, k).every(L => L.tokens.length === 1 && loneRow(L, H, lines[k], lines[k], true))) H.rowsFrom = lines[k];
                    break;
                }
            }
        });
        // A line with a digit, alike another sample's header and over rows
        // aligned with it, is that header with a number in a name (#818):
        // "Name Port #2 Vlan" beside another sample's "Name Port # Vlan"
        // names its own columns, never rows read by the other's names.
        // (Each word it holds otherwise than the header, in place, has a
        // digit: the header's words, a number added to a name.)
        const headerList = [...headers].filter(H => H.kind === 'text' && !H.notHeader);
        const numbered = (H, L) => H.sample !== L.sample && H.indent === L.indent && H.tokens.length === L.tokens.length && H.tokens[0].text === L.tokens[0].text &&
            alike(H.body.replace(/\s+/g, ' '), L.body.replace(/\s+/g, ' ')) && L.tokens.every((t, k) => t.text === H.tokens[k].text || /\d/.test(t.text));
        // numbered() first needs the same indent, word count and first word,
        // so look headers up by those instead of trying every header on every
        // row (rows x headers was quadratic on long outputs, #509).
        const shapeKey = X => X.indent + '\u0000' + X.tokens.length + '\u0000' + X.tokens[0].text;
        // (Each sample keeps one header of each indent, body and words:
        // that is all numbered() reads of a header, so copies of one
        // header, a table's header repeated through a long output, answer
        // alike, and trying every copy was rows x copies again, #858. The
        // words as well as the body: a tab view keeps a line's body.)
        const headersByShape = new Map();
        const seenHeaders = new Map();
        for (const H of headerList) {
            if (!H.tokens.length) continue; // numbered() never matches a header with no words
            if (!seenHeaders.has(H.sample)) seenHeaders.set(H.sample, new Set());
            const seen = seenHeaders.get(H.sample);
            const same = JSON.stringify([H.indent, H.body, H.tokens.map(t => t.text)]);
            if (seen.has(same)) continue;
            seen.add(same);
            const k = shapeKey(H);
            if (!headersByShape.has(k)) headersByShape.set(k, []);
            headersByShape.get(k).push(H);
        }
        all.forEach(lines => lines.forEach((L, i) => {
            if (L.kind !== 'data' || !L.hasDigit || L.kv || L.eq || L.legend || L.tokens.length < 3) return;
            if (!(headersByShape.get(shapeKey(L)) || []).some(H => numbered(H, L))) return;
            let j = i + 1;
            while (j < lines.length && lines[j].kind === 'sep') j++;
            const R = lines[j];
            if (!R || R.kind !== 'data' || R.kv || R.tokens.length < 2 || !aligned(L, R)) return;
            L.kind = 'text';
            headers.add(L);
        }));
        const dataKeys = new Set();
        const bodies = new Map();
        all.forEach(lines => lines.forEach(L => {
            if (L.kind === 'data') dataKeys.add(key(L));
            if (L.kind === 'text') {
                if (!bodies.has(key(L))) bodies.set(key(L), new Set());
                bodies.get(key(L)).add(L.body);
            }
        }));
        // (Not a line over a dashed separator, a header: "Vlan  Name  Egress
        // rule …" over "---- ----", beside another table's "Vlan  Name",
        // review 2 of #518.)
        all.forEach(lines => lines.forEach(L => {
            if (L.kind === 'text' && !L.legend && !L.emptyLabel && !L.overSep && L.tokens.length >= 2 && !headers.has(L) && isAnchor(L.tokens[0].text) &&
                (dataKeys.has(key(L)) || bodies.get(key(L)).size > 1)) L.kind = 'data';
        }));
        variantLines(all, headers);
    }

    // At most this many distinct lines per indent are compared in
    // variantLines (pairs grow with the square).
    const MAX_VARIANTS = 400;

    // A gap of two spaces or more, then words up to a ":" (or " :") with a
    // value after it: the next "label: value" pair of a line (review 2 of
    // #518).
    const LABEL_AFTER_GAP = /\S\s{2,}[A-Za-z][\w /().-]{0,40}?\s?:(?:\s+\S|$)/;

    /**
     * legendLike: text is two or more entries, two spaces or more apart,
     * each a short key, "-" or "=" and a word ("S-Static   D-Dynamic", "1
     * = 802.1x …;   1+ = 802.1x use EST;", "IPoE indicates IPv4-IPoE,  *
     * indicates …"): a legend, no value.
     */
    function legendLike(text) {
        const items = text.trim().split(/\s{2,}/);
        return items.length >= 2 && items.every(x => /^\S{1,3}(?: [-=] \S| ?[-=] ?[A-Za-z])|^\S{1,8} indicates /.test(x));
    }

    /** lcsLength is the length of the longest common subsequence of word lists a and b, words with a digit never alike. */
    function lcsLength(a, b) {
        let prev = new Array(b.length + 1).fill(0);
        for (let i = 1; i <= a.length; i++) {
            const cur = [0];
            for (let j = 1; j <= b.length; j++) cur[j] = a[i - 1] === b[j - 1] && !/\d/.test(a[i - 1]) ? prev[j - 1] + 1 : Math.max(prev[j], cur[j - 1]);
            prev = cur;
        }
        return prev[b.length];
    }

    /**
     * variantLines finds lines that are one line with values in other
     * places (#518): at one indent, in any sample, two lines whose first
     * words differ, each a word with no digit, that share words with no
     * digit in order (at least three, at least half the longer line's
     * words, one with two letters in a row; two such as "is disabled", or
     * an address, may be a value by chance): "Full-duplex, 100Mb/s, media
     * type is RJ45" and "Auto-duplex, Auto-speed, media type is unknown".
     * Such a family is one statement line: each line gets L.variantKey
     * (stmtKey), so its first word is a value, not a lead word or a name,
     * and a text line of it is data, not a header or a void line. Two
     * lines under one line (in one block of a sample) are two lines, never
     * one family. Label lines, legends, headers and the lines over a
     * table's rows or a dashed separator are left out.
     */
    function variantLines(all, headers) {
        const byIndent = new Map(); // indent → body → {words, lines, blocks}
        // A line's block: the line above it with a smaller indent, in its
        // sample (none at the top level).
        const blockOf = new Map();
        // A line with lines under it (a record's first line) → its sample.
        const headOf = new Map();
        // A line's slot (review 2 of #518): its sample, the kind of line its
        // block is under (that line's first word, "#" when it has a digit:
        // "Gi0/1 is up" and "Gi0/2 is up" are one kind, "Input:" and
        // "Output:" two) and its place among the block's lines at its
        // indent. Two records hold one line in one role at one slot.
        const slotOf = new Map();
        // A title (review 2 of #518): a line right before a header, or
        // before a line at a smaller indent that is not data and has rows
        // after it (a table's header: "Router Link States (Area 1)" over
        // "Link ID  ADV Router …" and its rows).
        const titles = new Set();
        all.forEach((lines, si) => {
            const stack = [];
            const place = new Map(); // block|indent → lines so far
            lines.forEach((L, i) => {
                if (L.kind === 'blank') return;
                while (stack.length && lines[stack[stack.length - 1]].indent.length >= L.indent.length) stack.pop();
                if (stack.length) {
                    const P = lines[stack[stack.length - 1]];
                    blockOf.set(L, `${si}|${stack[stack.length - 1]}`);
                    headOf.set(P, si);
                    const pk = `${stack[stack.length - 1]}|${L.indent}`;
                    const n = place.get(pk) || 0;
                    place.set(pk, n + 1);
                    const pw = P.tokens && P.tokens[0] ? P.tokens[0].text : '';
                    slotOf.set(L, `${si}|${/\d/.test(pw) || (P.vtokens && P.vtokens[0] && P.vtokens[0].span) ? '#' : pw}|${n}`);
                }
                stack.push(i);
            });
            const next = j => {
                while (j < lines.length && (lines[j].kind === 'blank' || lines[j].kind === 'sep')) j++;
                return j;
            };
            lines.forEach((L, i) => {
                const j = next(i + 1);
                const N = lines[j];
                if (!N) return;
                const R = lines[next(j + 1)];
                if (headers.has(N) || N.overSep || N.overRows || N.stack ||
                    (N.indent.length < L.indent.length && N.kind === 'text' && N.tokens.length >= 3 && !N.body.includes(':') && R && R.kind === 'data' && R.indent === N.indent)) titles.add(L);
            });
        });
        all.forEach(lines => lines.forEach(L => {
            if ((L.kind !== 'data' && L.kind !== 'text') || L.kv || L.eq || L.pkv || L.legend || L.emptyLabel || L.stack || L.rowOf || headers.has(L) || L.overSep || L.overRows) return;
            if (L.tokens.length < 3 || L.tokens.length > 24 || UNSAFE.test(L.raw)) return;
            const words = L.tokens.map(t => t.text);
            if (/\d/.test(words[0]) || (L.vtokens[0] && L.vtokens[0].span)) return;
            const b = words.join(' ');
            if (!byIndent.has(L.indent)) byIndent.set(L.indent, new Map());
            const m = byIndent.get(L.indent);
            if (!m.has(b)) m.set(b, { words, lines: [], blocks: new Set(), heads: new Set(), slots: new Map() });
            m.get(b).lines.push(L);
            if (blockOf.has(L)) m.get(b).blocks.add(blockOf.get(L));
            // A title is no record of a value (review 2 of #518).
            if (titles.has(L)) return;
            if (headOf.has(L)) m.get(b).heads.add(headOf.get(L));
            if (slotOf.has(L)) {
                if (!m.get(b).slots.has(slotOf.get(L))) m.get(b).slots.set(slotOf.get(L), new Set());
                m.get(b).slots.get(slotOf.get(L)).add(blockOf.get(L));
            }
        }));
        byIndent.forEach((m, indent) => {
            const list = [...m.values()];
            if (list.length < 2 || list.length > MAX_VARIANTS) return;
            const parent = list.map((x, k) => k);
            const find = k => (parent[k] === k ? k : (parent[k] = find(parent[k])));
            const blocks = list.map(x => new Set(x.blocks)); // per family root
            const anchors = list.map(x => new Set(x.words.filter(isAnchor)));
            const pairs = [];
            for (let a = 0; a < list.length; a++) {
                for (let b = a + 1; b < list.length; b++) {
                    const x = list[a];
                    const y = list[b];
                    if (x.words[0] === y.words[0]) continue;
                    const longer = Math.max(x.words.length, y.words.length);
                    if (Math.abs(x.words.length - y.words.length) * 2 > longer) continue;
                    if (![...anchors[a]].some(w => anchors[b].has(w))) continue;
                    const n = lcsLength(x.words, y.words);
                    if (n >= 3 && n * 2 >= longer) pairs.push({ a, b, score: n / longer });
                }
            }
            // The most alike first; two lines under one line are two lines
            // ("Received # broadcasts …" and "Output # broadcasts …", or two
            // duplex lines of one interface), so two families meet only
            // when no block holds a line of each.
            pairs.sort((p, q) => q.score - p.score || p.a - q.a || p.b - q.b);
            pairs.forEach(({ a, b }) => {
                const ra = find(a);
                const rb = find(b);
                if (ra === rb || [...blocks[rb]].some(k => blocks[ra].has(k))) return;
                parent[rb] = ra;
                blocks[rb].forEach(k => blocks[ra].add(k));
            });
            const families = new Map();
            list.forEach((x, k) => {
                const r = find(k);
                if (!families.has(r)) families.set(r, []);
                families.get(r).push(x);
            });
            families.forEach((fam, r) => {
                if (fam.length < 2) return;
                const plan = familyPlan(fam);
                if (!plan) return;
                const fkey = `s|${indent}|${list[r].words.join(' ')}`;
                fam.forEach(x => x.lines.forEach(L => {
                    L.variantKey = fkey;
                    L.variantStart = plan.starts.get(x);
                    L.variantName = plan.name;
                    L.notHeader = true;
                    if (L.kind === 'text') L.kind = 'data';
                }));
            });
        });
    }


    /** lcsWords is the longest common subsequence of word lists a and b, words with a digit never alike. */
    function lcsWords(a, b) {
        const t = a.map(() => new Array(b.length + 1).fill(0));
        t.push(new Array(b.length + 1).fill(0));
        for (let i = a.length - 1; i >= 0; i--) {
            for (let j = b.length - 1; j >= 0; j--) t[i][j] = a[i] === b[j] && !/\d/.test(a[i]) ? t[i + 1][j + 1] + 1 : Math.max(t[i + 1][j], t[i][j + 1]);
        }
        const out = [];
        for (let i = 0, j = 0; i < a.length && j < b.length;) {
            if (a[i] === b[j] && !/\d/.test(a[i])) {
                out.push(a[i]);
                i++;
                j++;
            } else if (t[i + 1][j] >= t[i][j + 1]) i++;
            else j++;
        }
        return out;
    }

    // Names a family's start never takes (review of #518): words that
    // name nothing, or label words of the line's other values.
    const FAMILY_BAD_NAMES = new Set(['value', 'link', 'this_port', 'not', 'identifier', 'type', 'is', 'mode', 'state', 'status']);

    /**
     * familyPlan decides whether a family of lines (variantLines, each
     * {words, lines, blocks}) is one line, and how (review of #518). The
     * lines share words in order; each line's start is its words before
     * the first of them. The family is one line only when its starts are a
     * value in one role:
     * - two lines with different starts are in different records (blocks)
     *   of one sample ("Full-duplex, 100Mb/s," and "Auto-duplex,
     *   Auto-speed," in two interfaces), or both are records' first lines,
     *   with lines under them, in one sample ("Standard IP access list
     *   a" and "Extended IP access list b" over their entries), or
     * - a start has a digit, where the others have words (100Mb/s and
     *   Auto-speed).
     * Starts that never vary within a sample and have no digit are label
     * phrases ("Spanning tree", "Storm control"; "Router" and "Summary
     * Network" over "Link States"): the lines stay apart, literal or each
     * a line of its own.
     * The whole start is one value, named from the label words that follow
     * it on every line ("{{ x }} Link States"), up to "is" or a word with
     * punctuation; "name" when it is the subject of "is" and has a digit
     * in every line ("Gigabit 0/0 is up", "Loopback 1 is up", as a
     * section start's subject is named); or, when a "," ends the start (a clause of values), from
     * the word every first word ends in after a "-" ("Full-duplex",
     * "Auto-duplex": duplex). No good name, no family. Returns {starts: Map
     * member → start length in words, name} or null.
     */
    function familyPlan(fam) {
        const skel = fam.slice(1).reduce((acc, x) => lcsWords(acc, x.words), fam[0].words);
        if (skel.length < 3) return null;
        const starts = new Map();
        for (const x of fam) {
            const s = x.words.indexOf(skel[0]);
            if (s < 1) return null;
            // Two spaces inside the start: not one phrase.
            const toks = x.lines[0].tokens;
            for (let k = 1; k < s; k++) if (toks[k].start - toks[k - 1].end > 1) return null;
            starts.set(x, s);
        }
        const startText = x => x.words.slice(0, starts.get(x)).join(' ');
        const startWords = x => x.words.slice(0, starts.get(x));
        // A value: a digit in some start, or two starts in two records of
        // one sample.
        // The digit counts only when every word of the start has one (review
        // 2 of #518): in "Received 0" and "Output 0" the words are labels,
        // each the same wherever it is, and only the number is a value.
        const digit = fam.some(x => startWords(x).every(w => /\d/.test(w)));
        // Two records: one slot (the same place under the same kind of line,
        // in one sample) with different starts in two blocks. A label that
        // differs between records sits at a place of its own ("Group name is
        // …" and "IP redundancy name is …" after different lines), and a
        // title over a table is no record (variantLines).
        // (Starts that differ only in a number, "Output 3" and "Output 4",
        // are one label with a number: no different starts.)
        const label = x => startWords(x).map(w => (/\d/.test(w) ? '#' : w)).join(' ');
        let records = false;
        for (let a = 0; a < fam.length && !records; a++) {
            for (let b = a + 1; b < fam.length && !records; b++) {
                if (label(fam[a]) === label(fam[b])) continue;
                records = [...fam[a].slots.keys()].some(k => fam[b].slots.has(k)) || [...fam[a].heads].some(si => fam[b].heads.has(si));
            }
        }
        if (!digit && !records) return null;
        // Words alone, two or more, before the shared words are a label
        // phrase ("Spanning tree feature …" and "Storm control feature …",
        // review 2 of #518), unless a "," ends them (a clause of values,
        // "Auto-duplex, Auto-speed,").
        const plain = x => !startWords(x).some(w => /\d/.test(w)) && startWords(x).length > 1 && !/,$/.test(startWords(x)[startWords(x).length - 1]);
        if (fam.some(plain)) return null;
        // The name.
        const lastOfStart = fam.map(x => x.words[starts.get(x) - 1]);
        let name = '';
        if (/^(is|are)$/.test(skel[0]) && fam.every(x => x.words.slice(0, starts.get(x)).some(w => /\d/.test(w)))) {
            // The subject of a sentence, a name with a digit in every line
            // ("Gigabit 0/0 is up", "Loopback 1 is up"): what a section
            // start's subject is named.
            name = 'name';
        } else if (lastOfStart.every(w => /^[A-Za-z0-9/()-]*[A-Za-z0-9)]$/.test(w))) {
            const label = [];
            for (const w of skel) {
                if (STOPWORDS.has(w.toLowerCase()) || !/^[A-Za-z][A-Za-z-]*[A-Za-z]$/.test(w)) break;
                if (!fam.every(x => x.words[starts.get(x) + label.length] === w)) break;
                label.push(w);
            }
            name = snake(label.join(' '));
            // A label with a value after it names that value; the start is
            // its type ("{{ ip_access_list_type }} IP access list {{
            // ip_access_list }}", review 2 of #518).
            if (name && fam.every(x => x.words.length > starts.get(x) + label.length)) name = `${name}_type`;
        } else if (lastOfStart.every(w => /,$/.test(w))) {
            const tails = fam.map(x => (x.words[0].match(/^[A-Za-z]+-([A-Za-z]{3,}),?$/) || [])[1]);
            if (tails.every(t => t && t.toLowerCase() === tails[0].toLowerCase())) name = snake(tails[0]);
        }
        if (!name || name.length < 3 || FAMILY_BAD_NAMES.has(name) || VALUE_WORDS.has(name) || STOPWORDS.has(name)) return null;
        return { starts, name };
    }

    /**
     * runBefore is the line before lines[i] at its indent, past lines
     * indented deeper than it (no blank or separator line between), or the
     * line right before it; null at the top.
     */
    function runBefore(lines, i) {
        const L = lines[i];
        let k = i - 1;
        while (k >= 0 && lines[k].kind !== 'blank' && lines[k].kind !== 'sep' && lines[k].indent.length > L.indent.length) k--;
        if (k >= 0 && k < i - 1 && lines[k].kind !== 'blank' && lines[k].kind !== 'sep') return lines[k];
        return i > 0 ? lines[i - 1] : null;
    }

    /** sameStarts: every word of A starts where B's word in its place does (two rows of one run, #518). */
    function sameStarts(A, B) {
        return A.tokens.length === B.tokens.length && A.tokens.every((t, k) => t.start === B.tokens[k].start);
    }

    /** alignedCount is how many of H's words start or end where one of R's words does. */
    function alignedCount(H, R) {
        const starts = new Set(R.tokens.map(t => t.start));
        const ends = new Set(R.tokens.map(t => t.end));
        return H.tokens.filter(t => starts.has(t.start) || ends.has(t.end)).length;
    }

    /** aligned: two or more of H's words start or end where one of R's words does. */
    function aligned(H, R) {
        return alignedCount(H, R) >= 2;
    }

    function groupName(ctx, want) {
        return freeName(ctx.groupNames, snake(want) || 'records');
    }

    // VOID_WHY ranks the reasons addVoid is given, most telling first: a
    // line voided for two keeps the first (explainNotes, #581).
    const VOID_WHY = ['sep', 'header', 'legend', 'continuation', 'other'];

    /**
     * addVoid leaves sample line L to the void group. why says what the
     * heuristic read it as, for explainNotes: 'sep', 'header' (a table's
     * header line), 'legend' (markLegends, #576), 'continuation' (a line under a section's first line)
     * or 'other' (the default).
     */
    function addVoid(ctx, L, sep, why = 'other') {
        ctx.voidWhy = ctx.voidWhy || new Map();
        const was = ctx.voidWhy.get(L);
        if (!was || VOID_WHY.indexOf(why) < VOID_WHY.indexOf(was)) ctx.voidWhy.set(L, why);
        let text;
        if (sep) {
            const parts = L.tokens.map(t => sepRegex(t.text));
            text = parts.every(Boolean) ? L.indent + parts.map(r => `{{ ignore("${r}") }}`).join(' ') : `${L.indent}${L.body} {{ _start_ }}`;
        } else {
            // (A line's first word starting "##" is ignore()d too: TTP
            // reads a template line starting "##" as a comment, #597.7.)
            const parts = L.tokens.map((t, k) => (UNSAFE.test(t.text) || (k === 0 && COMMENT_LEAD.test(t.text)) ? ignoreLiteral(t.text) : xmlText(t.text)));
            if (parts.some(p => p === null)) return;
            const exact = ctx.exactVoids && ctx.exactVoids.has(L.indent + L.body) ? ' | _exact_' : '';
            text = `${L.indent}${parts.join(' ')} {{ _start_${exact} }}`;
        }
        if (!ctx.voids.has(text)) {
            ctx.voids.set(text, true);
        }
        ctx.voidLines.push(L);
        ctx.voidTextOf = ctx.voidTextOf || new Map();
        ctx.voidTextOf.set(L, text);
    }

    /**
     * sepStart is the template line that starts a record at its separator
     * line (#509), or null. It is for a list record type with a record
     * that lacks its first label after a separator: TTP would add that
     * record's values to the record before it, as nothing starts a new
     * one. The separator line can start each record (as well as the first
     * label, for a record with no separator before it) when it is the same
     * text before every record that has one, and the void group's line for
     * it matches no other line, which it then no longer holds: two groups
     * must not match one line.
     */
    function sepStart(ctx, rt) {
        if (!rt.records.some(r => r.missing)) return null;
        const seps = rt.records.filter(r => r.sep).map(r => r.sep);
        const own = new Set(seps);
        const key = L => L.indent + L.body;
        if (seps.some(L => key(L) !== key(seps[0]) || !ctx.voidTextOf || !ctx.voidTextOf.has(L))) return null;
        const text = ctx.voidTextOf.get(seps[0]);
        if (ctx.voidLines.some(L => ctx.voidTextOf.get(L) === text && !own.has(L))) return null;
        ctx.voids.delete(text);
        ctx.voidLines = ctx.voidLines.filter(L => !own.has(L));
        return { indent: seps[0].indent, parts: seps[0].tokens.map(t => ({ lit: t.text })), startIndicator: true, src: seps, from: rt, key: 'sep|' + key(seps[0]) };
    }

    /**
     * uniteRightHeaders: a header over a right-aligned column of numbers
     * ("  PID" over "    1" and "29080") stands where its widest number
     * puts it, so the same header at another indent is the same table
     * (#594) when the rows of one of them are right-aligned at different
     * indents. (Other headers keep their indent: the same words one space
     * in are often another table, sliced by other columns.) Only headers
     * of the same words are the same table: "ID Name Count" and "ID Owner
     * Region" at other indents are two. tables is buildLevel's key →
     * {order, instances}; unites them in place.
     */
    function uniteRightHeaders(tables) {
        const rightCol = it => !it.headers && it.rows.some((r, k) => k > 0 && NUMBER_WORD.test(r.tokens[0].text) && rightAligned(it.rows[0], r));
        const words = it => it.header.tokens.map(t => t.text).join(' ');
        const byWords = new Map();
        [...tables.keys()].filter(k => /^h\|[^/]*$/.test(k)).forEach(k => {
            // (A key's instances share their first word and word count,
            // not always their words: a key joins another of the same
            // set of headers.)
            const w = [...new Set(tables.get(k).instances.map(words))].sort().join('\n');
            if (!byWords.has(w)) byWords.set(w, []);
            byWords.get(w).push(k);
        });
        byWords.forEach(keys => {
            if (keys.length < 2 || !keys.some(k => tables.get(k).instances.some(rightCol))) return;
            keys.sort((a, b) => tables.get(a).order - tables.get(b).order);
            const into = tables.get(keys[0]);
            keys.slice(1).forEach(k => {
                into.instances.push(...tables.get(k).instances);
                tables.delete(k);
            });
        });
    }

    /**
     * headerSplits gives buildLevel the key of a table under a header. The
     * key is the header's indent, first word and word count (each line's,
     * when stacked), so a column renamed in another software version is
     * still the same table. Two headers of one key with other words in one
     * occurrence of a level are two tables (#600 item 6: "Interface
     * Status Protocol" and "Interface Address Mask" in one sample): each
     * gets a key of its own, and their rows are never read under one
     * line's names. A header of that key seen in no such occurrence joins
     * the one it shares the most words with, in place (a renamed column);
     * with no one best, it is a table of its own. Lines holding "|" or
     * ":" (framed label lines read as headers) are left as before.
     */
    function headerSplits(instances) {
        // (A line of "#" marks keys after the word lines: a table under
        // "#" over "Port" is in the family of one under "Port", tagSplit's,
        // #818.)
        const lead = hs => hs.filter(h => !markLine(h)).concat(hs.filter(markLine));
        const base = it => 'h|' + lead(it.headers || [it.header]).map(h => `${h.indent}|${h.tokens[0].text}|${h.tokens.length}`).join('/');
        const words = it => (it.headers || [it.header]).map(h => h.tokens.map(t => t.text).join(' ')).join('\n');
        const seen = new Map(); // base key → [Set of words, per occurrence]
        instances.forEach(list => list.forEach(items => {
            const here = new Map();
            items.forEach(it => {
                if (it.kind !== 'table' || !it.header || it.eq) return;
                if (!here.has(base(it))) here.set(base(it), new Set());
                here.get(base(it)).add(words(it));
            });
            here.forEach((ws, k) => {
                if (!seen.has(k)) seen.set(k, []);
                seen.get(k).push(ws);
            });
        }));
        const split = new Map(); // base key → Map(words → key)
        seen.forEach((occ, k) => {
            const apart = [...new Set(occ.filter(ws => ws.size >= 2).flatMap(ws => [...ws]))];
            // (Column names only: a line with "|" or ":" is a framed label
            // line or a label, not a header of columns.)
            if (apart.length === 0 || occ.some(ws => [...ws].some(w => /[|:]/.test(w)))) return;
            const to = new Map(apart.map((w, n) => [w, `${k}|#${n}`]));
            const same = (a, b) => {
                const x = a.split(/\s+/);
                const y = b.split(/\s+/);
                return x.filter((v, n) => v === y[n]).length;
            };
            new Set(occ.flatMap(ws => [...ws])).forEach(w => {
                if (to.has(w)) return;
                const score = apart.map(a => same(a, w));
                const best = Math.max(...score);
                to.set(w, best > 0 && score.filter(s => s === best).length === 1 ? to.get(apart[score.indexOf(best)]) : `${k}|#${to.size}`);
            });
            split.set(k, to);
        });
        return it => {
            const k = base(it);
            return split.has(k) ? split.get(k).get(words(it)) : k;
        };
    }

    /**
     * buildLevel builds the groups for one level. instances is, per sample,
     * a list of item lists: each list is one occurrence of the enclosing
     * section's body (or the whole sample at the top level).
     */
    function buildLevel(ctx, instances, depth, parent) {
        const groups = [];
        const sections = new Map();
        const tables = new Map();
        const pipes = new Map();
        const stmts = new Map();
        const order = { n: 0 };
        const stmtRuns = []; // per instance: ordered cluster keys
        // A statement line with the rows' shape of a headerless table at
        // this level (sameShape with its first row) is a one-row instance of
        // that table (#520): one "via" line under one route, two under the
        // next, are one table, not a statement line and a table that both
        // match every "via" line. The same word count alone is not enough:
        // "192.0.2.1 is directly connected now" is no row of "10 up 1500
        // 9000 0".
        const rowKey = L => 'r|' + L.indent + '|' + rowShape(L);
        const firstRows = new Map();
        instances.forEach(list => list.forEach(items => items.forEach(it => {
            if (it.kind !== 'table' || it.header || it.eq) return;
            const k = rowKey(it.rows[0]);
            if (!firstRows.has(k)) firstRows.set(k, []);
            firstRows.get(k).push(it.rows[0]);
        })));
        // (Or with the shape of a table's rows right-aligned with them at
        // another indent, #520.)
        const rightKey = L => 'a|' + rowShape(L) + '|' + L.tokens[0].end + (NUMBER_WORD.test(L.tokens[0].text) ? '' : `|${L.tokens[1].start}|${L.tokens[2] ? L.tokens[2].start : ''}`);
        const rightRows = new Map();
        firstRows.forEach(rs => rs.forEach(r => {
            if (!/\d/.test(r.tokens[0].text) || r.tokens.length < 2) return;
            if (!rightRows.has(rightKey(r))) rightRows.set(rightKey(r), []);
            rightRows.get(rightKey(r)).push(r);
        }));
        const rowOfTable = L => (firstRows.get(rowKey(L)) || []).some(r => sameShape(L, r)) ||
            (/\d/.test(L.tokens[0].text) && (rightRows.get(rightKey(L)) || []).some(r => rightAligned(L, r) && sameShape(L, r)));
        // Headerless tables of one run are one table (#520): two that follow
        // each other with no line between them, at one indent (or right-
        // aligned), whatever their rows' shapes, and two of one shape
        // right-aligned at different indents. tableKeys unites their keys.
        const unite = new Map();
        const findKey = k => {
            while (unite.has(k) && unite.get(k) !== k) k = unite.get(k);
            return k;
        };
        const join = (a, b) => {
            const x = findKey(a);
            const y = findKey(b);
            if (x !== y) unite.set(y, x);
        };
        let seq = 0;
        const seqOf = new Map();
        // Padded label/value records (#509): recordsOf, with the labels
        // that start a record type after a summary block in any occurrence
        // starting one in every occurrence, so two groups never share a
        // label.
        const typeStarts = new Set();
        instances.forEach(list => list.forEach(items => recordsOf(items, new Set()).forEach((r, n) => {
            if (n > 0 && r.summarySplit) typeStarts.add(r.key);
        })));
        const headerKey = headerSplits(instances);
        // A label line that starts a section elsewhere at this level, with
        // no lines under it here ("Power Via MDI (PoE) .... [not
        // advertised]" beside the same label over its "Port Class" lines),
        // is one more start of that section, its body empty (#687): read as
        // a line of its own too, both its group's line and the section's
        // start matched it. Only dot-leader label lines: their leader says
        // the line is a label and its value, never a row. (Colon labels
        // are left as they were: "Port Members: NONE" beside the same
        // label over continuation lines, under rows read as section
        // starts, would pass gate 1 with the rows' values wrong.)
        const secKey = S => {
            const k = stmtKey(S);
            return k.leadLen > 0 || S.variantKey ? k.key : `t|${S.indent}|${tokType(keyLine(S).tokens[0].text)}`;
        };
        if (parent) {
            const secKeys = new Set();
            instances.forEach(list => list.forEach(items => items.forEach(it => it.kind === 'section' && it.start.kv && it.start.kv.dots && secKeys.add(secKey(it.start)))));
            if (secKeys.size) {
                instances.forEach(list => list.forEach(items => items.forEach((it, k) => {
                    if (it.kind === 'stmt' && it.line.kv && it.line.kv.dots && secKeys.has(secKey(it.line))) items[k] = { kind: 'section', start: it.line, body: [], joined: true };
                })));
            }
        }
        const recordTypes = new Map(); // start key → {key, order, records: [{lines, at}]}
        let at = 0;
        const stmtRunLines = []; // per instance: the statement lines, as stmtRuns
        instances.forEach(list => list.forEach(items => {
            const run = [];
            const runLines = [];
            let prevTable = null; // the item before, when a headerless table
            stmtRunLines.push(runLines);
            at++;
            // A statement line right before or after a headerless table's
            // row, at its indent (or right-aligned with it), with as many
            // chunks (cells two spaces apart, two or more) as that row, both
            // led by a value of one type, is a row of the run whose shape no
            // other row has ("Gi1/0/9  down  1500" among rows with an
            // address, #520). A line led by a word ("O  10.0.0.0/8 …") keeps
            // its word as literal text, and one holding a date-time or
            // duration (#514) keeps it one value. Its cells start with a
            // value of the kind the row's do (kindsFit), all but a third at
            // most ("# 10" under "0"): "0 errors   0 dropped" is a counter
            // line of two labelled values, not a row of "0   broadcast
            // packets".
            const joins = new Set();
            const isPlain = x => x && (x.kind === 'table' ? !x.header && !x.eq : joins.has(x));
            const edge = (x, last) => (x.kind === 'table' ? x.rows[last ? x.rows.length - 1 : 0] : x.line);
            // (A marked row, markedRow, is read by its words past the
            // mark, over or under the unmarked row it sits beside:
            // "*Gi0/3" right under " Gi0/2", "!eth1" over " eth2", #916
            // item 3.)
            const word0 = (L, R, ch, k) => (k === 0 && markedRow(L, R) ? ch[0].text.slice(1) : ch[0].text);
            const fitsRun = (L, R, after) => L.kind === 'data' && !L.kv && L.tokens.length >= 2 && L.sample === R.sample &&
                L.index === R.index + (after ? 1 : -1) && (L.indent === R.indent || rightAligned(L, R) || markedRow(L, R) || markedRow(R, L)) && chunksOf(L).length >= 2 && chunksOf(L).length === chunksOf(R).length &&
                /\d/.test(L.tokens[0].text) && tokType(word0(L, R, [L.tokens[0]], 0)) === tokType(word0(R, L, [R.tokens[0]], 0)) && L.vtokens.length === L.tokens.length &&
                chunksOf(L).filter((ch, k) => !kindsFit(new Set([kindOf(word0(L, R, ch, k))]), new Set([kindOf(word0(R, L, chunksOf(R)[k], k))]))).length * 3 <= chunksOf(L).length;
            for (let changed = true; changed;) {
                changed = false;
                items.forEach((x, k) => {
                    if (x.kind !== 'stmt' || joins.has(x)) return;
                    // (Or a row of any plain run of two or more rows in the
                    // list, as if it stood next to it: "ae0.0  up  default
                    // untagged unblocked" before a run of the same cells.)
                    const far = () => items.some((y, m) => y.kind === 'table' && !y.header && !y.eq && y.rows.length >= 2 &&
                        y.rows.some(R => fitsRun(x.line, Object.assign({}, R, { index: x.line.index + (m > k ? 1 : -1) }), m < k)));
                    if ((isPlain(items[k - 1]) && fitsRun(x.line, edge(items[k - 1], true), true)) ||
                        (isPlain(items[k + 1]) && fitsRun(x.line, edge(items[k + 1], false), false)) || far()) {
                        joins.add(x);
                        changed = true;
                    }
                });
            }
            const recs = new Map(); // item index → the records starting in it
            recordsOf(items, typeStarts).forEach(r => recs.set(r.item, (recs.get(r.item) || []).concat([r])));
            items.forEach((it, idx) => {
                if (it.kind === 'kvblock') {
                    (recs.get(idx) || []).forEach(r => {
                        if (!recordTypes.has(r.key)) recordTypes.set(r.key, { key: r.key, order: order.n++, records: [] });
                        recordTypes.get(r.key).records.push({ lines: r.lines, at, start: r.key, sep: r.sep, missing: r.missing });
                    });
                    return;
                }
                if (it.kind === 'stmt' && !it.line.kv && it.line.tokens.length >= 2 && (joins.has(it) || rowOfTable(it.line))) {
                    it = { kind: 'table', header: null, rows: [it.line] };
                }
                const plain = it.kind === 'table' && !it.header && !it.eq;
                if (plain) {
                    const k = rowKey(it.rows[0]);
                    it.setKey = rowShape(it.rows[0]);
                    seqOf.set(it, seq++);
                    const p = prevTable;
                    const pl = p && p.rows[p.rows.length - 1];
                    const r0 = it.rows[0];
                    // (Rows of cells two spaces apart: prose lines of one
                    // chunk are no table to unite.)
                    if (pl && pl.sample === r0.sample && pl.index + 1 === r0.index && (pl.indent === r0.indent || rightAligned(pl, r0)) &&
                        chunksOf(pl).length >= 2 && chunksOf(r0).length >= 2) join(rowKey(p.rows[0]), k);
                    if (/\d/.test(r0.tokens[0].text) && r0.tokens.length >= (NUMBER_WORD.test(r0.tokens[0].text) ? 2 : 3)) {
                        const a = rightKey(r0);
                        if (!unite.has(a)) unite.set(a, a);
                        join(a, k);
                    }
                }
                prevTable = plain ? it : null;
                if (it.kind === 'void') addVoid(ctx, it.line, false, it.why);
                else if (it.kind === 'sep') addVoid(ctx, it.line, true, 'sep');
                else if (it.kind === 'section') {
                    const k = stmtKey(it.start);
                    // Starts with a lead word group by it; others by the type of
                    // their first token, so "Gi0/0 is up, ..." and "Gi0/1 is
                    // administratively down, ..." share one group.
                    const key = k.leadLen > 0 || it.start.variantKey ? k.key : `t|${it.start.indent}|${tokType(keyLine(it.start).tokens[0].text)}`;
                    if (!sections.has(key)) sections.set(key, Object.assign(k, { order: order.n++, starts: [], bodies: [] }));
                    const sec = sections.get(key);
                    sec.starts.push(it.start);
                    sec.bodies.push(it.body);
                    if (it.joined) sec.joined = true;
                } else if (it.kind === 'table') {
                    // A stacked header's lines are void items already.
                    if (it.header && !it.headers && !it.more) addVoid(ctx, it.header, false, 'header');
                    // A header's first word and word count (each line's, when
                    // stacked): a column renamed in another software version is
                    // still the same table.
                    const key = it.eq ? 'eq' : it.header ? headerKey(it) : rowKey(it.rows[0]);
                    if (!tables.has(key)) tables.set(key, { order: order.n++, instances: [] });
                    tables.get(key).instances.push(it);
                } else if (it.kind === 'pipe') {
                    // A "|" table (pipeTables), read where it stands: in
                    // its section's records.
                    if (!pipes.has(it.inst.key)) pipes.set(it.inst.key, { order: order.n++, instances: [] });
                    pipes.get(it.inst.key).instances.push(it.inst);
                } else if (it.kind === 'stmt') {
                    run.push(addCluster(stmts, it.line, order));
                    runLines.push(it.line);
                }
            });
            stmtRuns.push(run);
        }));

        uniteRightHeaders(tables);

        // United headerless tables: one table, its instances in sample order.
        if (unite.size) {
            const into = new Map();
            [...tables.keys()].forEach(k => {
                const root = findKey(k);
                if (root === k && !into.has(k)) return;
                const t = tables.get(k);
                tables.delete(k);
                if (!into.has(root)) into.set(root, { order: t.order, instances: [] });
                const m = into.get(root);
                m.order = Math.min(m.order, t.order);
                m.instances.push(...t.instances);
            });
            into.forEach((m, root) => {
                if (tables.has(root)) {
                    const t = tables.get(root);
                    m.order = Math.min(m.order, t.order);
                    m.instances.push(...t.instances);
                }
                m.instances.sort((a, b) => seqOf.get(a) - seqOf.get(b));
                tables.set(root, m);
            });
        }
        const ordered = [];
        sections.forEach(s => ordered.push({ order: s.order, build: () => sectionGroup(ctx, s, depth) }));
        // Tables headerSplits keyed apart (one key, other words) are one
        // split, as tableGroup's are: their groups are tagged alike, so
        // no line of one stands in for another's and a row another's line
        // can read is in doubt (splitDoubts, #753 review).
        // So are all tables at this level under headers of one indent and
        // first word, of any word count ("Age (min)" and "Age").
        const splitFams = new Map();
        const tagSplit = (k, t, made) => {
            const m = /^h\|([^|]*)\|([^|]*)\|/.exec(k);
            if (!m) return made;
            const fk = `${m[1]}|${m[2]}`;
            if (!splitFams.has(fk)) splitFams.set(fk, {});
            const fam = splitFams.get(fk);
            const rows = new Set(t.instances.flatMap(it => it.rows));
            const first = t.instances[0];
            const head = Array.isArray(first.headers) ? first.headers.filter(h => !markLine(h)).pop() : first.header;
            const cols = tableColumns(first.headers || first.header, first.rows, first.rule, emptyNames(t.instances).get(first), tabIndented(t.instances));
            // (A group tableGroup split keeps its own rows, header and columns.)
            [].concat(made).forEach(g => {
                if (g.split) g.split.fam = fam;
                else g.split = { fam, rows, head, cols };
            });
            return made;
        };
        tables.forEach((t, k) => ordered.push({ order: t.order, build: () => (t.instances[0].eq ? eqGroup(ctx, t) : tagSplit(k, t, tableGroup(ctx, t))) }));
        pipes.forEach(t => ordered.push({ order: t.order, build: () => pipeGroup(ctx, t) }));
        // Record types of one record per occurrence that share a label are
        // one, so two groups (or two lines of the section's) don't match
        // one line. Types of several records keep their own start line.
        // Each type's occurrences (ats) and whether it has one record in
        // each (single) are kept as types merge, and the single merged types
        // are indexed by label key, so a type finds the first single one
        // sharing a label without a scan of them all (#509).
        const merged = [];
        const byKey = new Map(); // label key → [merged single type]
        recordTypes.forEach(rt => {
            rt.keySet = new Set(rt.records.flatMap(r => r.lines.map(pkvKey)));
            rt.ats = new Set(rt.records.map(r => r.at));
            rt.single = rt.ats.size === rt.records.length;
            let into = null;
            if (rt.single) {
                rt.keySet.forEach(k => {
                    const list = byKey.get(k);
                    if (!list) return;
                    // A type that is no longer single never is again.
                    const live = list.filter(m => m.single);
                    if (live.length !== list.length) byKey.set(k, live);
                    live.forEach(m => {
                        if (!into || m.mergedAt < into.mergedAt) into = m;
                    });
                });
            }
            if (!into) {
                rt.mergedAt = merged.length;
                merged.push(rt);
                if (rt.single) rt.keySet.forEach(k => byKey.set(k, [rt]));
                return;
            }
            into.records.push(...rt.records);
            rt.records.forEach(r => {
                if (into.ats.has(r.at)) into.single = false;
                into.ats.add(r.at);
            });
            if (into.single) {
                rt.keySet.forEach(k => {
                    if (!into.keySet.has(k)) byKey.set(k, (byKey.get(k) || []).concat([into]));
                });
            }
            rt.keySet.forEach(k => into.keySet.add(k));
        });
        merged.forEach(rt => ordered.push({ order: rt.order, build: () => recordGroup(ctx, rt, parent) }));

        // A table's one-word rows (cellRow, #917 item 1) are a list group of
        // their own, never lines of an "info" group or a section: there TTP
        // keeps the first match of a line only, so a second one-word row of
        // an unseen table was dropped, and reported by nothing (review
        // r938a).
        [...stmts].forEach(([k, c]) => {
            if (!c.lines.some(L => L.cellRow)) return;
            stmts.delete(k);
            stmtRuns.forEach((run, r) => {
                for (let j = run.length - 1; j >= 0; j--) {
                    if (run[j] !== k) continue;
                    run.splice(j, 1);
                    if (stmtRunLines[r]) stmtRunLines[r].splice(j, 1);
                }
            });
            ordered.push({
                order: c.order, build: () => {
                    const g = newGroup(groupName(ctx, 'records'), true);
                    g.lines = stmtLines(g, c);
                    return g;
                },
            });
        });
        if (stmts.size > 0) {
            if (parent) splitRepeats(stmts, stmtRuns, stmtRunLines);
            if (parent) {
                // Inside a section: lines once per section are its own lines;
                // a line repeated in one section gets a list group of its own.
                const repeated = new Set();
                stmtRuns.forEach(run => {
                    const seen = new Set();
                    run.forEach(k => {
                        if (seen.has(k)) repeated.add(k);
                        seen.add(k);
                    });
                });
                stmts.forEach((c, key) => {
                    if (repeated.has(key) && depth <= 3) {
                        ordered.push({
                            order: c.order, build: () => {
                                const g = newGroup(groupName(ctx, plural(c.leadText || 'entry')), true);
                                g.lines = stmtLines(g, c);
                                return g;
                            },
                        });
                    } else {
                        parent.lines.push(...stmtLines(parent, c));
                    }
                });
            } else {
                ordered.push({ order: [...stmts.values()][0].order, build: () => stmtGroups(ctx, stmts, stmtRuns) });
            }
        }
        ordered.sort((a, b) => a.order - b.order).forEach(o => {
            const g = o.build();
            (Array.isArray(g) ? g : [g]).forEach(x => x && groups.push(x));
        });
        return groups;
    }

    /**
     * splitRepeats splits a statement cluster led by one word whose lines
     * occur more than once in one section, each time with another wording
     * (its words, a digit-bearing one as any number) of another word
     * count, and with the same wordings in every section holding them,
     * into one cluster per wording (#530): "Last retransmission
     * scan length is 1, maximum is 1" and "Last retransmission scan time is
     * 0 msec, maximum is 0 msec" are two sentences of the section, not one
     * line repeated in it. Read as one, their words were one phrase in a
     * list group of its own. A cluster with a wording twice in one section
     * is a repeated line, and one whose wordings differ between sections a
     * list of items ("if-match cost 10", "if-match ip address …"): those
     * stay one. stmts and runs are
     * updated in place, the new clusters where the old one was.
     */
    function splitRepeats(stmts, runs, runLines) {
        // A line's wording: its words, each with a digit as "#".
        const wording = L => (L.vtokens || L.tokens).map(t => (/\d/.test(t.text) ? '#' : t.text)).join(' ');
        const split = new Set();
        const bad = new Set();
        const sets = new Map(); // key → its wordings in each section, in order
        runs.forEach((run, r) => {
            const seen = new Map(); // key → Set of wordings
            run.forEach((k, j) => {
                const w = wording(runLines[r][j]);
                if (!seen.has(k)) seen.set(k, new Set());
                const s = seen.get(k);
                if (s.size > 0) split.add(k);
                if (s.has(w)) bad.add(k);
                s.add(w);
            });
            // The same sentences in every section, of different lengths:
            // lines of one length that differ in a word differ in a value
            // ("fwname Interface inside …", "fwname Interface outside …").
            // A section may stop short: in every section the wordings come
            // in one order, the later ones missing in some ("Mean … rate"
            // then "Mean … load" in sections of interfaces of several
            // kinds, one group since #518). Items of a list come in any
            // order ("if-match ip …" alone, or after "if-match cost …").
            seen.forEach((s, k) => {
                const lens = [...s].map(w => w.split(' ').length);
                if (new Set(lens).size !== lens.length) bad.add(k);
                if (!sets.has(k)) sets.set(k, []);
                sets.get(k).push([...s]);
            });
        });
        sets.forEach((seqs, k) => {
            const longest = seqs.reduce((a, b) => (b.length > a.length ? b : a));
            if (!seqs.every(q => q.every((w, n) => w === longest[n]))) bad.add(k);
        });
        bad.forEach(k => split.delete(k));
        split.forEach(k => {
            if (!k.startsWith('w|')) split.delete(k);
        });
        if (split.size === 0) return;
        // One cluster per wording, numbered in order of first sight.
        const nth = new Map();
        const keyOf = (k, L) => {
            const w = wording(L);
            if (!nth.has(k)) nth.set(k, new Map());
            const m = nth.get(k);
            if (!m.has(w)) m.set(w, m.size + 1);
            return `${k}#${m.get(w)}`;
        };
        const out = new Map();
        stmts.forEach((c, k) => {
            if (!split.has(k)) return void out.set(k, c);
            c.lines.forEach(L => {
                const nk = keyOf(k, L);
                if (!out.has(nk)) out.set(nk, Object.assign({}, c, { key: nk, lines: [] }));
                out.get(nk).lines.push(L);
            });
        });
        stmts.clear();
        out.forEach((c, k) => stmts.set(k, c));
        runs.forEach((run, r) => run.forEach((k, j) => {
            if (split.has(k)) run[j] = keyOf(k, runLines[r][j]);
        }));
    }

    /**
     * stmtGroups puts the top-level statement lines in groups. When every
     * sample's statements start with the same line and none repeats, they
     * are one group "info" started by that line. Otherwise each run of
     * statements starting with one line is a group of its own (a list
     * group when that line repeats in a sample).
     */
    function stmtGroups(ctx, stmts, runs) {
        const nonEmpty = runs.filter(r => r.length > 0);
        const firsts = new Set(nonEmpty.map(r => r[0]));
        const repeats = nonEmpty.some(r => new Set(r).size !== r.length);
        if (firsts.size === 1 && !repeats) {
            const g = newGroup(groupName(ctx, 'info'), false);
            const startKey = [...firsts][0];
            const keys = [...stmts.keys()].sort((a, b) => (a === startKey ? -1 : b === startKey ? 1 : stmts.get(a).order - stmts.get(b).order));
            keys.forEach(k => g.lines.push(...stmtLines(g, stmts.get(k))));
            markStarts(g, stmts.get(startKey));
            return [g];
        }
        // Split each run where a line repeats or a known start appears:
        // every distinct first line of a block starts its own group.
        const blocks = new Map(); // start key → {keys:Set, list}
        nonEmpty.forEach((run, r) => {
            let cur = null;
            let seen = new Set();
            run.forEach(k => {
                if (!cur || seen.has(k) || (blocks.has(k) && cur.start !== k)) {
                    if (!blocks.has(k)) blocks.set(k, { start: k, keys: new Set([k]), list: false, count: 0, seen: new Map(), runs: new Map() });
                    cur = blocks.get(k);
                    cur.count++;
                    cur.runs.set(r, (cur.runs.get(r) || 0) + 1);
                    seen = new Set();
                }
                cur.keys.add(k);
                cur.seen.set(k, (cur.seen.get(k) || 0) + 1);
                seen.add(k);
            });
        });
        // A line in two blocks goes to the first block it was seen in, but
        // a block seen once, led by a word or label line, that ran into the
        // first of a repeated block (a heading before the records, then the
        // first record) gives that
        // record's lines to the repeated block when they occur there more
        // often: every line of a repeated block belongs to it (#517). A
        // block's start line is its own. So does a heading led by a value
        // ("5 in use, 5 most used" before "NAT from …" records, each with
        // its "flags idle …" line): kept there, the line's values were one
        // list paired with the records by position (review 1 of #602).
        const owner = new Map();
        const most = new Map();
        blocks.forEach(b => b.keys.forEach(k => {
            if (owner.has(k) && owner.get(k) === k) return;
            const n = b.seen.get(k);
            const was = owner.has(k) ? blocks.get(owner.get(k)) : null;
            // A date-time heading ("v|", #514) is one key in every sample:
            // once in each is once.
            const once = was && (was.count === 1 || (was.start.startsWith('v|') && [...was.runs.values()].every(c => c === 1)));
            if (k === b.start || !was || (once && b.count > 1 && was.keys.has(b.start) && n > most.get(k))) {
                owner.set(k, b.start);
                most.set(k, n);
            }
        }));
        nonEmpty.forEach(run => {
            const n = new Map();
            run.forEach(k => n.set(k, (n.get(k) || 0) + 1));
            n.forEach((c, k) => {
                if (c > 1 && blocks.has(owner.get(k))) blocks.get(owner.get(k)).list = true;
            });
        });
        const out = [];
        blocks.forEach(b => {
            const c0 = stmts.get(b.start);
            const g = newGroup(groupName(ctx, b.list ? plural(c0.leadText || 'record') : c0.leadText || 'info'), b.list);
            const keys = [...b.keys].filter(k => owner.get(k) === b.start).sort((x, y) => (x === b.start ? -1 : y === b.start ? 1 : stmts.get(x).order - stmts.get(y).order));
            keys.forEach(k => g.lines.push(...stmtLines(g, stmts.get(k))));
            markStarts(g, c0);
            out.push(g);
        });
        return out;
    }

    /** markStarts marks every template line made from the start cluster as a start, when there is more than one. */
    function markStarts(g, cluster) {
        // With no simulation left (the budget ran out), the lines made from
        // the start cluster.
        const startLines = g.lines.filter(l => l.parts.length && (budget && budget.out ? l.from === cluster : cluster.lines.some(L => simMatch(l, L.raw))));
        if (startLines.length > 1) startLines.forEach(markStart);
    }

    function markStart(tl) {
        const v = tl.parts.find(p => p.lit === undefined);
        if (v) v.start = true;
        else tl.startIndicator = true;
    }

    function sectionGroup(ctx, sec, depth) {
        const lead = sec.leadText ? plural(snake(sec.leadText)) : 'sections';
        const g = newGroup(groupName(ctx, sec.leadText ? snake(sec.leadText) : lead), true);
        // (Starts joined from lines with no body, buildLevel: their values
        // differ in kind, "[not advertised]" and "Not Supported", one value
        // each, #687.)
        const cluster = { lines: sec.starts, leadLen: sec.leadLen, leadText: sec.leadText, kv: sec.kv, fallbackName: 'name', sectionStart: true, wholeValue: !!sec.joined };
        g.lines = stmtLines(g, cluster);
        if (g.lines.length === 0) {
            // A start with no value: capture its last word. (Not a label
            // that ends in ":", "Inventory Management:": literal, the
            // line's start marked, review 2 of #518.)
            const L = sec.starts[0];
            const label = sec.starts.every(S => S.body === L.body) && /^[A-Za-z][\w/-]*:$/.test(L.tokens[L.tokens.length - 1].text) && !L.tokens.some(t => UNSAFE.test(t.text));
            if (label) {
                g.lines = [{ indent: L.indent, parts: L.tokens.map(t => ({ lit: t.text })), src: sec.starts }];
                markStart(g.lines[0]);
            } else g.lines = [{ indent: L.indent, parts: L.tokens.slice(0, -1).map(t => (UNSAFE.test(t.text) ? { name: uniqueName(g, 'text'), type: 'word' } : { lit: t.text })).concat([{ name: uniqueName(g, snake(L.tokens[0].text) || 'name'), type: 'word' }]), src: sec.starts }];
        }
        if (g.lines.length > 1) g.lines.forEach(markStart);
        // A section with no lead words is named by the kind of value that
        // leads it (#560): interfaces, addresses, prefixes or
        // mac_addresses, not sections, sections_2, …
        if (!sec.leadText) {
            const kind = leadKind(g, sec);
            if (kind) {
                ctx.groupNames.delete(g.name);
                g.name = groupName(ctx, kind);
            }
        }
        const children = buildLevel(ctx, [sec.bodies], depth + 1, g);
        g.children.push(...children);
        return g;
    }

    // A section's name by the kind of its leading value (leadKind).
    const LEAD_KINDS = { interface: 'interfaces', ip: 'addresses', prefix: 'prefixes', mac: 'mac_addresses' };

    /**
     * leadKind is the name of a section group g by the kind of value its
     * start lines lead with (#560): each start line's first capture, as
     * its own line reads it, when that capture is the line's first word
     * and every one is of one kind (typeName). '' when they aren't, or
     * the simulation budget is spent.
     */
    function leadKind(g, sec) {
        if (budget && budget.out) return '';
        const vals = [];
        for (const S of sec.starts) {
            const tl = g.lines.find(x => simMatch(x, S.raw) !== null);
            if (!tl || tl.parts.length === 0 || tl.parts[0].lit !== undefined || tl.parts[0].compound || tl.parts[0].prefix) return '';
            const caps = simMatch(tl, S.raw);
            if (!caps.length || caps[0] !== S.tokens[0].text.replace(/[,;:]$/, '')) return '';
            vals.push(caps[0]);
        }
        let kind = vals.length ? typeName(vals) : '';
        if (kind === 'interface' && !vals.every(leadIface)) return '';
        // ("25GE1/0/1" leads with a digit: typeName names no interface.)
        if (!kind && vals.length && vals.every(leadIface)) kind = 'interface';
        return LEAD_KINDS[kind] || '';
    }

    // An interface name that names a section (leadKind): a known
    // interface type and a number ("Ethernet1", "Gi0/1", "Port-channel10",
    // "Vlan10"), or a name with a slot/port path ("Te1/0/1", "et-0/0/1");
    // never an address family or instance ("IPv6", "inet6",
    // "EIGRP-IPv4", "VLAN0001"), a model ("RTX1200") or a label ("HA1",
    // "SlotID2").
    const IFACE_TYPE = /^(?:ethernet|eth|gigabitethernet|gige|gi|ge|fastethernet|fa|tengigabitethernet|tengige|te|twentyfivegige|twe|tw|fortygigabitethernet|fortygige|fo|hundredgige|hundredgigabitethernet|hu|\d+ge|eth-trunk|meth|xe|et|port-channel|po|bundle-ether|be|loopback|lo|vlan|vlanif|serial|se|tunnel|tu|mgmt|management|null|nve|ae|irb|bond|br|wlan|eno|ens|enp\w*|dialer|cellular|multilink|atm|pos|cable|bdi|bvi|virtual-access|virtual-template)\d+(?:[/.:]\d+)*$/i;
    const leadIface = v => !/^(?:ipv\d|inet\d|vlan\d{4})$/i.test(v) && (IFACE_TYPE.test(v) || /^[A-Za-z][A-Za-z-]*\d+(?:\/\d+)+(?:[.:]\d+)?$/.test(v));

    /**
     * columnTypes sets each table instance's column types (c.types) and,
     * with no header, its literal columns (c.lits), over the rows of every
     * instance in its set (instances with one set of columns), and the
     * value-type names of the columns, once over every set of sets (one
     * group's, #520). Each row gets its instance (r.col).
     */
    function columnTypes(sets, header) {
        // Column types over every row of every instance of a set: each set
        // (a row shape, #520) keeps its own.
        const valuesOf = set => {
            const values = new Map();
            set.forEach(c => c.rows.forEach(r => Object.entries(r.cells).forEach(([n, toks]) => {
                if (!values.has(n)) values.set(n, []);
                values.get(n).push(toks);
            })));
            return values;
        };
        const info = sets.map(set => {
            // (With no header, brackets and a "," glued to every value of
            // a column are literal text around its capture, #519.)
            const wraps = header ? new Map() : columnWraps(set, valuesOf(set));
            const values = valuesOf(set);
            // A cell of several words makes its column a table cell: words
            // one space apart, as many as there are; a cell that
            // overflowed, a wide one (#513).
            const wide = new Set(set.flatMap(c => [...(c.wide || [])]));
            const types = new Map();
            values.forEach((vals, n) => {
                types.set(n, wide.has(n) ? 'wide' : vals.some(v => v.length > 1) ? 'cell' : colType(vals.map(v => tokType(v[0]))));
            });
            return { set, values, types, lits: new Map(), prev: new Map(), wraps };
        });
        // A table with no header (#519): connecting words in every row of a
        // set stay literal, and the columns are named by their values: one
        // name per column over every set of the group (#520), so a column
        // that holds an address in one shape and "Local" in another is one
        // field, not ip_2 on one line and col3 on the other.
        if (!header) {
            info.forEach(x => {
                const rows = x.set.flatMap(c => c.rows);
                let prev = '';
                x.set[0].names.forEach(n => {
                    const vals = x.values.get(n) || [];
                    const one = vals.length === rows.length && vals.every(v => v.length === 1 && v[0] === vals[0][0]) ? vals[0][0] : null;
                    // (A connecting word with a mark glued before it,
                    // "*via", is literal in one row too, #597.5: the mark
                    // is a best-path flag, the word no value.)
                    if (one !== null && (rows.length >= 2 || markedConnector(one)) && literalCell(one)) {
                        x.lits.set(n, one);
                        prev = isAnchor(one) && !STOPWORDS.has(one.toLowerCase()) ? snake(one) : '';
                        return;
                    }
                    x.prev.set(n, prev);
                    prev = '';
                });
            });
            // The columns in the order they stand: by their median start.
            const at = new Map();
            info.forEach(x => setPositions(x.set).forEach((p, i) => {
                const n = x.set[0].names[i];
                if (!at.has(n) || p.s < at.get(n)) at.set(n, p.s);
            }));
            const rename = new Map();
            const used = new Set();
            [...at.keys()].sort((a, b) => at.get(a) - at.get(b)).forEach(n => {
                const own = info.filter(x => x.prev.has(n));
                if (own.length === 0) return;
                const vals = own.flatMap(x => x.values.get(n) || []);
                const prevs = new Set(own.map(x => x.prev.get(n)));
                const prev = prevs.size === 1 ? [...prevs][0] : '';
                let want = vals.length && vals.every(v => v.length === 1) ? typeName(vals.map(v => v[0])) || prev : prev;
                // (A duration in rows led by "via", a route's next hops:
                // how long the route has been up, ntc's uptime, #597.8.)
                if (want === 'age' && own.every(x => [...x.lits.values()].some(v => /^[*>+]*via$/i.test(v)))) want = 'uptime';
                if (!want) return;
                rename.set(n, freeName(used, want));
            });
            if (rename.size) {
                info.forEach(x => {
                    x.set.forEach(c => {
                        c.names = c.names.map(n => rename.get(n) || n);
                        c.rows.forEach(r => {
                            r.cells = Object.fromEntries(Object.entries(r.cells).map(([n, v]) => [rename.get(n) || n, v]));
                        });
                    });
                    const re = m => new Map([...m].map(([n, v]) => [rename.get(n) || n, v]));
                    x.types = re(x.types);
                    x.lits = re(x.lits);
                    x.wraps = re(x.wraps);
                });
            }
        }
        info.forEach(x => x.set.forEach(c => {
            c.types = x.types;
            c.lits = x.lits;
            c.wraps = x.wraps;
            c.rows.forEach(r => {
                r.col = c;
            });
        }));
    }

    // A value's wrapping: an opening bracket glued before it, and a closing
    // bracket and a "," or ";" glued after it.
    const WRAP = /^([([<]?)(.*?)([)\]>]?[,;]?)$/;
    const CLOSE = { '(': ')', '[': ']', '<': '>' };

    /**
     * columnWraps finds a header-less set's columns whose every value is
     * one word wrapped alike (#519): "(192.0.2.6)", "[110/3],", "Eth1/1,".
     * The wrapping is literal text glued to the capture, so the value is
     * the address, not "(192.0.2.6)" or "192.0.2.1,". Brackets around a
     * value with no digit stay in it ("(active)": a tag). A column whose
     * values are all the same ("[ether]") is left as it is when it is
     * literal text (literalCell). Strips the wrapping from the rows' cells in place;
     * returns name → {pre, suf}.
     */
    function columnWraps(set, values) {
        const out = new Map();
        values.forEach((vals, n) => {
            if (vals.length < 2 || vals.some(v => v.length !== 1) || (vals.every(v => v[0] === vals[0][0]) && literalCell(vals[0][0]))) return;
            const ms = vals.map(v => v[0].match(WRAP));
            let [, pre, , suf] = ms[0];
            // A word in brackets is a tag, brackets and all ("(active)");
            // the brackets of an address or number are not its value.
            if (pre && ms.some(m => !/\d/.test(m[2]))) {
                if (!/[,;]$/.test(suf) || ms.some(m => m[1] !== pre)) return;
                pre = '';
                suf = suf.slice(-1);
                ms.forEach(m => {
                    m[2] = m[1] + m[2] + m[3].slice(0, -1);
                    m[1] = '';
                    m[3] = suf;
                });
            }
            if (!pre && !suf) return;
            // A bracket closes the one it opens, and the value is left.
            if ((pre && !suf.startsWith(CLOSE[pre])) || (!pre && /^[)\]>]/.test(suf))) return;
            if (ms.some(m => m[1] !== pre || m[3] !== suf || m[2] === '' || /[,;]$/.test(m[2]) || UNSAFE.test(m[2]))) return;
            out.set(n, { pre, suf });
        });
        if (out.size) {
            set.forEach(c => c.rows.forEach(r => out.forEach((w, n) => {
                const v = r.cells[n];
                if (v && v.length === 1) r.cells[n] = [v[0].slice(w.pre.length, v[0].length - w.suf.length)];
            })));
        }
        return out;
    }

    /**
     * chunkColumns reads a headerless table united from rows of other word
     * counts (#520) by its chunks (words one space apart, set apart by two
     * or more spaces), when every row has the same number of them: a chunk
     * whose word count differs between rows is one phrase cell ("Chunk
     * Manager", "Timers" under one process column); one of the same word
     * count in every row is that many columns. Returns tableColumns' result
     * per instance, or null.
     */
    function chunkColumns(instances) {
        const rows = instances.flatMap(it => it.rows);
        if (rows.length < 2 || rows.every(r => r.tokens.length === rows[0].tokens.length)) return null;
        const chunks = new Map(rows.map(r => [r, chunksOf(r)]));
        const n = chunks.get(rows[0]).length;
        if (n < 2 || rows.some(r => chunks.get(r).length !== n)) return null;
        // Per chunk: its word count when the same in every row, else a
        // phrase, less the words before and after it that hold a digit in
        // every row ("0 Chunk Manager", "0 Timers": a TTY number, then the
        // process).
        const shape = Array.from({ length: n }, (_, k) => {
            const cs = rows.map(r => chunks.get(r)[k]);
            const w = cs[0].length;
            if (cs.every(c => c.length === w)) return { w };
            const min = Math.min(...cs.map(c => c.length));
            let lead = 0;
            while (lead < min - 1 && cs.every(c => /\d/.test(c[lead].text))) lead++;
            let tail = 0;
            while (lead + tail < min - 1 && cs.every(c => /\d/.test(c[c.length - 1 - tail].text))) tail++;
            return { w: 0, lead, tail };
        });
        // A phrase is anchored by the cells either side of it: never the
        // row's first cell, which only the line's start would anchor.
        if (shape[0].w === 0 && shape[0].lead === 0) return null;
        // A phrase is a name ("Chunk Manager", "OSPF-1 Hello"): at most one
        // of its words holds a digit. Words with more are a sentence
        // ("is directly connected, 5w0d, Loopback0"), whose words stay
        // literal text on lines of their own shapes.
        const phraseOf = (sh, c) => c.slice(sh.lead, c.length - sh.tail);
        if (shape.some((sh, k) => sh.w === 0 && rows.some(r => phraseOf(sh, chunks.get(r)[k]).filter(t => /\d/.test(t.text)).length > 1))) return null;
        const names = [];
        shape.forEach(sh => {
            for (let i = 0; i < (sh.w || sh.lead + 1 + sh.tail); i++) names.push(`col${names.length + 1}`);
        });
        return instances.map(it => ({
            names: names.slice(),
            rows: it.rows.map(r => {
                const cells = {};
                let at = 0;
                chunks.get(r).forEach((ch, k) => {
                    const sh = shape[k];
                    if (sh.w) {
                        ch.forEach(t => (cells[names[at++]] = [t.text]));
                        return;
                    }
                    ch.slice(0, sh.lead).forEach(t => (cells[names[at++]] = [t.text]));
                    cells[names[at++]] = ch.slice(sh.lead, ch.length - sh.tail).map(t => t.text);
                    ch.slice(ch.length - sh.tail).forEach(t => (cells[names[at++]] = [t.text]));
                });
                return { line: r, cells };
            }),
        }));
    }

    /**
     * setPositions is a headerless table set's columns' median start and
     * end positions, in its names' order.
     */
    function setPositions(set) {
        const names = set[0].names;
        const at = names.map(() => ({ s: [], e: [] }));
        set.forEach(c => c.rows.forEach(r => {
            let k = 0;
            names.forEach((n, i) => {
                const toks = r.cells[n];
                if (!toks || !toks.length || k >= r.line.tokens.length) return;
                at[i].s.push(r.line.tokens[k].start);
                k = Math.min(k + toks.length, r.line.tokens.length);
                at[i].e.push(r.line.tokens[k - 1].end);
            });
        }));
        const med = xs => (xs.length ? xs.slice().sort((a, b) => a - b)[xs.length >> 1] : -99);
        return at.map(a => ({ s: med(a.s), e: med(a.e) }));
    }

    /**
     * kindOf is a token's kind of value: num (a number), ip, prefix, mac,
     * iface (an interface name: Serial0/0, Null0), digit (another value
     * with a digit) or word.
     */
    function kindOf(tok) {
        const t = tokType(tok);
        if (t === 'digit' && INTERFACE.test(tok)) return 'iface';
        return t === 'int' || t === 'sint' || t === 'float' ? 'num' : t;
    }

    /**
     * setKinds is the kinds of value (kindOf) each column of a set holds; a
     * cell of several words is a word.
     */
    function setKinds(set) {
        return set[0].names.map(n => {
            const kinds = new Set();
            set.forEach(c => c.rows.forEach(r => {
                const v = r.cells[n];
                if (!v || !v.length) return;
                kinds.add(v.length > 1 ? 'word' : kindOf(v[0]));
            }));
            return kinds;
        });
    }

    /**
     * kindsFit: two columns may be one when they hold a kind of value in
     * common (a number and another value with a digit count as one: "3222"
     * and "3222?"). A number never lines up with a word, an address with a
     * word, a MAC with a number or an interface name with an uptime.
     */
    function kindsFit(a, b) {
        if (a.size === 0 || b.size === 0) return true;
        const num = k => k === 'num' || k === 'digit';
        return [...a].some(x => b.has(x) || (num(x) && [...b].some(num)));
    }

    /**
     * alignSets lines up the columns of a headerless table's sets (#520:
     * one per row shape) by where they are and what they hold. The sets,
     * most rows first, each join the first cluster whose first set (its
     * reference) they line up with: in order, by their median start or end
     * position, each pair of a kind (kindsFit), and every column of the
     * narrower of the two matched. A set's columns take the names of the
     * reference's they match, and one with no match a name of its own, so
     * a column keeps one name on every line of its cluster ("speed" is
     * col7 whether a row's reason is "none" or "Link not connected"). A
     * set that lines up with no cluster's reference starts its own: a
     * number column under another shape's word column is no match, nor is
     * one that leaves out a column that lines up with another as well as
     * the one it matched, or matches two columns more than SKIP apart, nor a set with a column of words and numbers
     * both; a shape with no confident match is read as a table of its own. Renames
     * each instance's names and cells in place; returns the clusters, each
     * a list of sets.
     */
    function alignSets(sets) {
        const size = set => set.reduce((n, c) => n + c.rows.length, 0);
        const order = sets.slice().sort((a, b) => size(b) - size(a));
        const SKIP = 4;
        // The names a set's columns take from ref's, or null when they
        // don't line up.
        // A set with a column of words and numbers both ("--" in some rows,
        // a speed in others) was sliced by position alone: it may hold one
        // column's values under another's in some rows, so it lines up
        // with no other set.
        const mixed = kinds => kinds.some(k => k.has('word') && (k.has('num') || k.has('digit') || k.has('iface')));
        const match = (set, ref) => {
            const sp = setPositions(set);
            const rp = ref.pos;
            const sk = setKinds(set);
            if (mixed(sk) || mixed(ref.kinds)) return null;
            const sn = set[0].names;
            const rn = ref.set[0].names;
            const cost = (i, j) => (kindsFit(sk[i], ref.kinds[j]) ? Math.min(Math.abs(sp[i].s - rp[j].s), Math.abs(sp[i].e - rp[j].e)) : Infinity);
            // d[i][j]: the cheapest lining up of sn[0..i) with rn[0..j).
            const d = Array.from({ length: sn.length + 1 }, () => new Array(rn.length + 1).fill(Infinity));
            d[0][0] = 0;
            for (let i = 0; i <= sn.length; i++) {
                for (let j = 0; j <= rn.length; j++) {
                    if (i > 0) d[i][j] = Math.min(d[i][j], d[i - 1][j] + SKIP);
                    if (j > 0) d[i][j] = Math.min(d[i][j], d[i][j - 1] + SKIP);
                    if (i > 0 && j > 0) d[i][j] = Math.min(d[i][j], d[i - 1][j - 1] + cost(i - 1, j - 1));
                }
            }
            const to = new Map();
            for (let i = sn.length, j = rn.length; i > 0 || j > 0;) {
                if (i > 0 && j > 0 && d[i][j] === d[i - 1][j - 1] + cost(i - 1, j - 1)) {
                    to.set(sn[i - 1], rn[j - 1]);
                    i--;
                    j--;
                } else if (i > 0 && d[i][j] === d[i - 1][j] + SKIP) {
                    i--;
                } else j--;
            }
            if (to.size !== Math.min(sn.length, rn.length)) return null;
            // Each pair stands within SKIP of the other: one further off
            // ("down" of "Physical Interface down  0" under "(normal" of
            // "Cause Class 0 (normal event)  0") is a guess.
            if ([...to].some(([n, m]) => cost(sn.indexOf(n), rn.indexOf(m)) > SKIP)) return null;
            // A column left out that would line up as well with a column
            // of the other set makes the match a guess ("Idle (Admin)":
            // "Idle" or "(Admin)" under "558720"): no match.
            // (As well: within SKIP, and closer than SKIP more than the
            // other column's own match.)
            const si = new Map(sn.map((n, i) => [n, i]));
            const ri = new Map(rn.map((m, j) => [m, j]));
            const by = new Map([...to].map(([n, m]) => [ri.get(m), si.get(n)]));
            const guess = sn.some((n, i) => !to.has(n) && rn.some((m, j) => cost(i, j) <= SKIP && (!by.has(j) || cost(i, j) < cost(by.get(j), j) + SKIP))) ||
                rn.some((m, j) => !by.has(j) && sn.some((n, i) => cost(i, j) <= SKIP && (!to.has(n) || cost(i, j) < cost(i, ri.get(to.get(n))) + SKIP)));
            return guess ? null : to;
        };
        const clusters = [];
        order.forEach(set => {
            let to = null;
            const into = clusters.find(cl => (to = match(set, cl.ref)));
            if (!into) {
                // (A column of its own is named after the reference's.)
                const next = Math.max(0, ...set[0].names.map(n => Number((/^col(\d+)$/.exec(n) || [0, 0])[1]))) + 1;
                clusters.push({ ref: { set, pos: setPositions(set), kinds: setKinds(set) }, sets: [set], next });
                return;
            }
            into.sets.push(set);
            set[0].names.forEach(n => {
                if (!to.has(n)) to.set(n, `col${into.next++}`);
            });
            set.forEach(c => {
                c.names = c.names.map(n => to.get(n));
                if (c.wide) c.wide = new Set([...c.wide].map(n => to.get(n)));
                if (c.joinWide) c.joinWide = new Set([...c.joinWide].map(n => to.get(n)));
                c.rows.forEach(r => {
                    r.cells = Object.fromEntries(Object.entries(r.cells).map(([n, v]) => [to.get(n), v]));
                });
            });
        });
        return clusters.map(cl => cl.sets);
    }

    /**
     * sameCell: two header cells name one column: the same text, or one
     * the other shortened (its letters, in order, the same first letter:
     * "Dplx" and "Duplex", #753 review).
     */
    function sameCell(a, b) {
        if (a === undefined || b === undefined) return false;
        if (a === b) return true;
        const x = a.toLowerCase().replace(/[^a-z0-9]/g, '');
        const y = b.toLowerCase().replace(/[^a-z0-9]/g, '');
        const [s, l] = x.length <= y.length ? [x, y] : [y, x];
        if (s.length < 2 || s === l || s[0] !== l[0]) return false;
        let i = 0;
        for (const c of l) if (c === s[i]) i++;
        return i === s.length;
    }

    /**
     * unitIn: a header cell names a unit ("Age (min)", "Age(sec)", "Age
     * Mins"): a bracketed part, or a unit word (UNIT_WORD).
     */
    function unitIn(cell) {
        return /[([][^)\]]*[)\]]/.test(cell) || cell.split(/[\s()[\]]+/).some(w => w && UNIT_WORD.test(w));
    }

    /**
     * SIDE_WORD: words that say which side, way or end of a thing a column
     * holds (#763): "Rx" and "Tx", "Local" and "Remote". Two cells that
     * differ in such a word are two columns, whatever else they share. A
     * word maps to its family; words of one family say the same. A word
     * with another reading is in no family (#793): "Pri" may be priority
     * ("pri=100/110" in "show standby brief"), "Rem" remaining, "Cur"
     * a reading now, where "Current" may be a bias current in mA, and
     * "Next" a next hop, no "New". Nor "Upstream" (in cable output a
     * channel, no remote end) or "Loc" (a location), #796; and words of
     * one side but another sense are families of their own (#796): "Prev"
     * and "Old", "End" and "Last", "Start" and "First", "Hi" and
     * "Upper", "Lo" and "Lower", "To" and "Dst", "From" and "Src".
     */
    const SIDE_WORD = new Map(Object.entries({
        in: 'in', input: 'in', inbound: 'in', ingress: 'in', rx: 'in', rcv: 'in', rcvd: 'in', rcd: 'in', recv: 'in', receive: 'in', received: 'in',
        out: 'out', output: 'out', outbound: 'out', egress: 'out', tx: 'out', xmit: 'out', xmt: 'out', transmit: 'out', transmitted: 'out', send: 'out', sent: 'out', snt: 'out',
        src: 'src', source: 'src', from: 'from',
        dst: 'dst', dest: 'dst', destination: 'dst', to: 'to',
        local: 'local', near: 'local', self: 'local', own: 'local',
        remote: 'remote', rmt: 'remote', far: 'remote', peer: 'remote', neighbor: 'remote', neighbour: 'remote', nbr: 'remote', partner: 'remote',
        up: 'up', down: 'down',
        min: 'min', minimum: 'min', max: 'max', maximum: 'max', avg: 'avg', average: 'avg', mean: 'avg',
        low: 'low', lo: 'low', lower: 'lower', high: 'high', hi: 'high', upper: 'upper',
        first: 'first', start: 'start', begin: 'start', last: 'last', end: 'end',
        old: 'old', prev: 'prev', previous: 'prev', new: 'new', current: 'cur',
        admin: 'admin', administrative: 'admin', oper: 'oper', operational: 'oper',
        inner: 'inner', inside: 'inner', outer: 'outer', outside: 'outer',
        primary: 'primary', main: 'primary', secondary: 'secondary', sec: 'secondary', backup: 'secondary', standby: 'secondary',
        ipv4: 'ipv4', ipv6: 'ipv6', v4: 'ipv4', v6: 'ipv6',
        uni: 'uni', unicast: 'uni', multi: 'multi', multicast: 'multi', mcast: 'multi', broad: 'broad', broadcast: 'broad', bcast: 'broad',
        good: 'good', bad: 'bad', ok: 'good', err: 'bad', error: 'bad', errors: 'bad',
        total: 'total', free: 'free', used: 'used', avail: 'free', available: 'free',
        user: 'user', system: 'system', sys: 'system',
    }));

    /**
     * cellWords: a header cell's words, lowercase: split at spaces,
     * punctuation and a lowercase letter before a capital ("RingNo",
     * "RxPkts"); "#", "No", "Num" and "Number" are one word ("Nbr" is
     * a neighbor, SIDE_WORD).
     */
    function cellWords(cell) {
        // (A "No" before the other words counts them, one after them
        // numbers one, #818: "# Port" and "Port #", "Num Ent" and "Ent
        // No" are two columns; "# Ent" and "Num Ent" are one.)
        const ws = cell.replace(/#/g, ' no ').replace(/([a-z])([A-Z])/g, '$1 $2').toLowerCase().split(/[^a-z0-9]+/)
            .filter(Boolean).map(w => (/^(?:no|num|number)$/.test(w) ? 'no' : w));
        return ws.length > 1 && ws[0] === 'no' && ws.some(w => w !== 'no') ? ['no^', ...ws.slice(1)] : ws;
    }

    // Known short forms of header words that are not their consonants
    // (#786): a cut-short word or a rename that shares only a stem. A
    // cut-short word on no list is no abbreviation: "Stat" may be
    // "Status" or "Static", "Int" "Interface", "Interval" or
    // "Internal", "Mem" "Members" or "Memory", "Prefix" no
    // "Prefixlen". The list holds short forms that head columns in the
    // corpus for a word that heads them too, with one reading only.
    const SHORT_FORM = new Map(Object.entries({
        addr: 'address', proto: 'protocol', prot: 'protocol', state: 'status',
        intf: 'interface', iface: 'interface', desc: 'description', descr: 'description',
        prio: 'priority', ver: 'version', encap: 'encapsulation', len: 'length',
    }));

    // Endings that make another form of a word (#786): a plural ("es"), a
    // past ("ed"), "ing", "er" and their plurals, after the word's last
    // letter doubled or not ("Dropped", "Running"). (A plural "s" is one
    // letter, no abbreviation already.)
    const INFLECTION = /^(?:es|ed|ing|ings|er|ers)$/;

    /** inflected: l is s with an ending of another form of the word ("Prefixes", "Dropped"). */
    function inflected(s, l) {
        if (!l.startsWith(s)) return false;
        const rest = l.slice(s.length);
        return INFLECTION.test(rest) || (rest[0] === s[s.length - 1] && INFLECTION.test(rest.slice(1)));
    }

    // Known consonant short forms of header words (#793): a word's
    // consonants match another's often ("Port" and "Parity", "Vrf" and
    // "Verify", "Mdl" model or module, "Rts" routes or rates, "Dly"
    // delay or daily), so only a short form on this list is one. The list
    // holds short forms that head columns in the corpus for a word that
    // heads them too, with one reading only ("Tmr", the owner's, heads
    // none yet). A plural of both is one too ("Msgs", "Grps").
    const CONSONANT_FORM = new Map(Object.entries({
        dplx: 'duplex', pkt: 'packet', pkts: 'packets', cnt: 'count', pwr: 'power', msg: 'message', tmr: 'timer',
        grp: 'group', tbl: 'table', fltr: 'filter', bndl: 'bundle', srvc: 'service', intrfce: 'interface',
        versn: 'version', hldtme: 'holdtime', hlo: 'hello', pkg: 'package', shrd: 'shared', actv: 'active', lrn: 'learn',
    }));

    /**
     * abbreviates: s is l shortened (#763, #774 review, #786): a known
     * short form of l (SHORT_FORM: "Addr", "Proto", "Intf", and
     * "State" for "Status"), or a known consonant short form of it
     * (CONSONANT_FORM, #793: "Dplx", "Pkts", "Cnt" for "Count"; not
     * "Cnt" for "Content", "Prts" for "Parts", #775, "Rt" for "Root",
     * "Mdl" for "Module", "Rts" for "Rates", "Port" for "Parity").
     * Never another form of the word (inflected: "Prefix" and "Prefixes",
     * "Connect" and "Connected", "Drop" and "Dropped"): a count of
     * prefixes is no prefix, and nothing tells such a rename from another
     * column. Any other cut-short word, or a word that only shares a stem
     * ("State" and "Stats", "Policy" and "Police", "Stat" and "Status",
     * "Int" and "Interface"), is another word.
     */
    function abbreviates(s, l) {
        if (inflected(s, l)) return false;
        if (SHORT_FORM.get(s) === l || CONSONANT_FORM.get(s) === l) return true;
        // (A plural of both: "Msgs" and "Messages".)
        return s.length > 1 && s.endsWith('s') && l.endsWith('s') && CONSONANT_FORM.get(s.slice(0, -1)) === l.slice(0, -1);
    }

    /**
     * nearSynonyms: two header cells may name one column renamed in another
     * software version (#763, owner's rule): they share a word ("Main IP"
     * and "Primary IP": "Main" and "Primary" are one family, SIDE_WORD;
     * "Port #" and "Port No"), or one abbreviates the other ("Proto" and
     * "Protocol", "State" and "Status"). A shared word is enough only when
     * no other word is left in either cell (not a lone "ID" or "No",
     * #796: "Port" and "Port ID", "VLAN" and "VLAN-ID", "Seq" and "Seq
     * No", "Port Id" and "Port Num" are two columns); a shared "No" or "ID" with another
     * word left is not (#775): "Native Vlan" and "Voice Vlan", "RxPkts"
     * and "RxBytes", "CRC Errors" and "Frame Errors" (#774 review), "Seq
     * No" and "Ack No", "RingNo" and "BridgeNo" (#775) are two columns.
     * Never when a word only
     * one of them has says a side ("Rx", "Remote", "In", "Partner"):
     * "RxPkts" and "TxPkts", "Local Addr" and "Remote Addr", "Remote Port"
     * and "Port" are two columns.
     */
    function nearSynonyms(a, b) {
        const wa = cellWords(a);
        const wb = cellWords(b);
        const same = (x, y) => x === y ||
            (SIDE_WORD.has(x) ? SIDE_WORD.get(x) === SIDE_WORD.get(y) : !SIDE_WORD.has(y) && (abbreviates(x, y) || abbreviates(y, x)));
        const left = [...wb];
        const lone = [];
        let shared = 0;
        wa.forEach(x => {
            const k = left.findIndex(y => same(x, y));
            if (k < 0) lone.push(x);
            else {
                left.splice(k, 1);
                shared++;
            }
        });
        lone.push(...left);
        if (lone.some(w => SIDE_WORD.has(w))) return false;
        // (A shared "No" or "ID" says nothing of what is numbered: with
        // another word left, "Seq No" and "Ack No", "Area ID" and "Router
        // ID", "VlanNo" and "PortNo" are two columns, #775. A lone "ID" or
        // "No" is another column too, #796: "Port" and "Port ID", "Seq"
        // and "Seq No", and an "ID" is no "No": "Port Id" and "Port Num".)
        if (shared) return lone.length === 0;
        const ja = wa.join('');
        const jb = wb.join('');
        return ja.length <= jb.length ? abbreviates(ja, jb) : abbreviates(jb, ja);
    }

    /**
     * renamesInPlace: header b's columns may take header a's names by
     * place (#513, #693, #753 review): b holds a's words, or, in another
     * sample, it is a's cells at the same places (the same widths) with
     * one renamed at most,
     * a column renamed in another software version ("Main IP" and
     * "Primary IP"). Never when a cell of one is the other's in another
     * place, also shortened ("Dplx Spd" and "Speed Duplex"); when a
     * renamed cell names a unit ("Age (min)" and "Age (sec)", "Age" and
     * "Age (min)", "Age Mins" and "Age Secs"): it measures something else;
     * or when a renamed column's values are of another kind than a's
     * ("Status" over "up" and "Speed" over "1000"). ca and cb are the two
     * headers' columns (tableColumns), one name per column, in order.
     */
    // wordsMoved: columns ca and cb, from headers of the same words, each
    // column of both under header words, name their columns from other
    // words (#818): one-space header words over no data that each
    // instance's rows place otherwise ("Port Ch | Vlan" and "Port | Ch
    // Vlan"). Neither naming is sure, so neither is the other's. (Where a
    // column of one is under no header word, "col9", its rows ran
    // together and the other's naming stands, as before: #594's "top",
    // #814.)
    function wordsMoved(ca, cb) {
        const fallback = n => /^col\d+(?:_\d+)?$/.test(n);
        if (!ca || !cb) return false;
        // (A "#" one instance's columns have and the other's haven't comes
        // from a header line of "#" marks only one has: never the same
        // columns, #818.)
        if (ca.names.some(fromMark) !== cb.names.some(fromMark) || (ca.names.length === cb.names.length && ca.names.some((n, k) => fromMark(n) !== fromMark(cb.names[k])))) return true;
        if (ca.names.length !== cb.names.length) return false;
        return !ca.names.some(fallback) && !cb.names.some(fallback) && ca.names.some((n, k) => n !== cb.names[k]);
    }

    function renamesInPlace(a, b, ca, cb) {
        if (!a || !b) return true;
        const text = h => h.tokens.map(x => x.text).join(' ');
        if (text(a) === text(b)) return !wordsMoved(ca, cb);
        // (Two tables in one sample are two tables: "Port Input Drops"
        // then "Port Output Drops", #753 review 3.)
        if (a.sample === b.sample) return false;
        if (!ca || !cb || ca.names.length !== cb.names.length) return false;
        const ac = headerCells(a);
        const bc = headerCells(b);
        if (ac.length !== bc.length) return false;
        const at = cs => cs.map(x => x.start - cs[0].start).join(',');
        if (at(ac) !== at(bc)) return false;
        const at2 = bc.map((x, k) => [ac[k].text, x.text]);
        if (at2.some(([x, w], k) => !sameCell(x, w) && ac.some((y, j) => j !== k && sameCell(y.text, w)))) return false;
        const other = at2.filter(([x, w]) => x !== w);
        if (other.length > 1 || other.some(([x, w]) => unitIn(x) || unitIn(w))) return false;
        // (A renamed cell is a near-synonym of the one it renames, #763:
        // "Main IP" and "Primary IP"; "Proto" and "Media" are two columns.)
        if (other.some(([x, w]) => !nearSynonyms(x, w))) return false;
        // (Never a "#" column for one beside it in another header: with
        // "Port # | Port No" in one sample, "Port #" and "Port No" are two
        // columns in every sample, #804 review 3.)
        if (markNames) {
            const pairs = ca.names.map((n, k) => `${n}\u0000${cb.names[k]}`).filter((key, k) => ca.names[k] !== cb.names[k] && (fromMark(ca.names[k]) || fromMark(cb.names[k])));
            if (pairs.some(key => markNames.together.has(key))) return false;
            pairs.forEach(key => markNames.renamed.add(key));
        }
        const kinds = (c, n) => {
            const out = new Set();
            c.rows.forEach(r => {
                const v = r.cells[n];
                if (v && v.length) out.add(v.length > 1 ? 'word' : kindOf(v[0]));
            });
            return out;
        };
        return ca.names.every((n, k) => n === cb.names[k] || kindsFit(kinds(ca, n), kinds(cb, cb.names[k])));
    }

    /**
     * splitSiblings: a and b are groups of one table split (tableGroup's,
     * or headerSplits' keys) from headers of other names, which
     * renamesInPlace would not give one name set.
     */
    const siblingMemo = new WeakMap();
    function splitSiblings(a, b) {
        if (!a || !b || a === b || !a.split || !b.split || a.split.fam !== b.split.fam || a.split.rows === b.split.rows) return false;
        if (!siblingMemo.has(a.split)) siblingMemo.set(a.split, new Map());
        const memo = siblingMemo.get(a.split);
        if (!memo.has(b.split)) {
            const x = a.split;
            const y = b.split;
            memo.set(b.split, !(renamesInPlace(x.head, y.head, x.cols, y.cols) || renamesInPlace(y.head, x.head, y.cols, x.cols)));
        }
        return memo.get(b.split);
    }

    /**
     * oneRenamed: header lines a and b have the same cells in the same
     * order, one of them named otherwise, a name the other header has
     * nowhere ("# Port" and "Port #", "Port #2" and "Port #", at any
     * widths; not "Speed Duplex" and "Duplex Speed", the same columns
     * moved, #693).
     */
    function oneRenamed(a, b) {
        if (!a || !b) return false;
        const ac = headerCells(a);
        const bc = headerCells(b);
        if (ac.length !== bc.length) return false;
        const diff = ac.map((x, k) => k).filter(k => ac[k].text !== bc[k].text);
        return diff.length === 1 && !bc.some(y => y.text === ac[diff[0]].text) && !ac.some(y => y.text === bc[diff[0]].text);
    }

    /**
     * splitDoubts puts in doubt every row of a group a table split made
     * that a line of another group of that split can read (#753 review):
     * the two read it under other names, so whichever reads it, gate 1
     * fails rather than pass with a value under another column's name.
     */
    function splitDoubts(ctx, groups) {
        const made = [];
        const walk = gs => gs.forEach(g => {
            if (g.split) made.push(g);
            walk(g.children);
        });
        walk(groups);
        // (A check of what is already built: it runs past the simulation
        // budget, which only bounds the building.)
        const limit = budget && budget.limit;
        if (budget) budget.limit = Infinity;
        try {
            made.forEach(g => g.split.rows.forEach(L => {
                // (Its own reading: by its lines, or a line left out for
                // another that reads its lines alike, anchorLines.)
                const own = g.lines.concat(g.split.gone || []).find(tl => readingOf(tl, L.raw));
                made.forEach(h => {
                    if (!splitSiblings(g, h)) return;
                    // (Headers of other samples with their cells at the
                    // same places, one renamed ("# Port" and "Port #",
                    // oneRenamed): their rows look alike, and only kinds would keep a
                    // line of one off the other's rows, so their lines are
                    // judged with kinds set aside, #809, #818.)
                    // (So are headers of the same words, grouped into
                    // other columns, wordsMoved, or over a line of "#"
                    // marks in one sample only.)
                    const words = x => x && x.tokens.map(t => t.text).join(' ');
                    const aside = !sameSample(g, h) && (oneRenamed(g.split.head, h.split.head) || (!!g.split.head && words(g.split.head) === words(h.split.head)));
                    if (h.lines.some(tl => {
                        const t = aside ? kindsAside(tl) : tl;
                        return readingOf(t, L.raw) && !(own && sameReading(own, t, L.raw, sameSample(g, h)));
                    })) {
                        ctx.doubts.push({ L, g: h });
                        // (Kinds aside, the row's own reading is a guess
                        // too: an unseen row of either is read by whichever
                        // line its kinds fit.)
                        if (aside) ctx.doubts.push({ L, g });
                    }
                });
            }));
        } finally {
            if (budget) budget.limit = limit;
        }
    }

    // ------------------------------------------- column() pins (#838)

    /** validHeader mirrors the engine's ValidColumnHeader, less what can't be written in column("…") plainly. */
    const validHeader = h => !!h && h[0] !== ' ' && h[h.length - 1] !== ' ' && !/[\t\r\n"\\|<>&{}]/.test(h) && !h.includes('  ');

    /**
     * wholeWordAt is where header text h stands in line x as a whole word
     * (set apart by a space or the line's ends), as the engine reads a
     * header line (compiled/column.go): the indexes of x, a line with its
     * tabs expanded.
     */
    function wholeWordAt(x, h) {
        const out = [];
        for (let i = x.indexOf(h); i >= 0; i = x.indexOf(h, i + 1)) {
            const end = i + h.length;
            if ((i === 0 || x[i - 1] === ' ') && (end === x.length || x[end] === ' ')) out.push(i);
        }
        return out;
    }

    /** runeCol is the display column of index i of an expanded line: characters before it. */
    const runeCol = (x, i) => Array.from(x.slice(0, i)).length;

    /**
     * headerCellsOf mirrors the engine's readHeaderLine: line raw read as
     * a header line of the header texts hs, {named: Map, others: [spans]},
     * 'ambiguous', or null when it doesn't hold each as a whole word.
     */
    function headerCellsOf(raw, hs) {
        const x = expandTabs(raw);
        const named = new Map();
        const covered = [];
        for (const h of hs) {
            const at = wholeWordAt(x, h);
            if (at.length === 0) return null;
            if (at.length > 1) return 'ambiguous';
            const start = runeCol(x, at[0]);
            named.set(h, { start, end: start + Array.from(h).length });
            covered.push([at[0], at[0] + h.length]);
        }
        const others = [];
        let col = 0;
        let from = -1;
        for (let i = 0; i < x.length;) {
            const ch = String.fromCodePoint(x.codePointAt(i));
            const inNamed = covered.some(([a, b]) => a <= i && i < b);
            if (ch === ' ' || inNamed) {
                if (from >= 0) others.push({ start: from, end: col });
                from = -1;
            } else if (from < 0) from = col;
            col++;
            i += ch.length;
        }
        if (from >= 0) others.push({ start: from, end: col });
        return { named, others };
    }

    /**
     * columnPass mirrors the engine's pass (ADR 0007, amended 2026-12-12):
     * value span v sits under header h of cells when it overlaps h's cell
     * and no other cell at all.
     */
    function columnPass(cells, h, v) {
        if (overlap(v, cells.named.get(h)) < 1) return false;
        for (const [n, c] of cells.named) if (n !== h && overlap(v, c) > 0) return false;
        return cells.others.every(c => overlap(v, c) === 0);
    }

    /**
     * headerAbove is the header line the engine finds for row i of lines
     * (a sample's lines, each read by rawOf) for header texts hs: the
     * cells of the nearest line above holding them all as whole words;
     * null when row i holds them itself (it is a header), when no line
     * above does, or when the nearest holds one twice. One forward pass
     * per lines and header set, kept with lines: scanning up from each row
     * made Generate quadratic in a table's rows (#838 review).
     */
    const headerIndex = new WeakMap();
    function headerAbove(lines, i, hs, rawOf = x => x) {
        let per = headerIndex.get(lines);
        if (!per) headerIndex.set(lines, (per = new Map()));
        const key = hs.join('\u0000');
        let at = per.get(key);
        if (!at) {
            at = new Array(lines.length);
            let cur = null;
            for (let j = 0; j < lines.length; j++) {
                const c = headerCellsOf(rawOf(lines[j]), hs);
                at[j] = c ? null : cur;
                if (c) cur = c;
            }
            per.set(key, at);
        }
        const c = at[i];
        return !c || c === 'ambiguous' ? null : c;
    }

    /**
     * captureSpans is where line tl's captures caps (simMatch's) stand in
     * raw: per variable, {start, end} in display columns (tabs expanded),
     * null for an empty capture, or null when a capture can't be placed.
     */
    function captureSpans(tl, raw, caps) {
        const out = [];
        let cur = 0;
        let k = 0;
        const space = c => c === undefined || c === ' ' || c === '\t';
        for (const p of tl.parts) {
            if (p.lit !== undefined) {
                const i = raw.indexOf(p.lit, cur);
                if (i < 0) return null;
                cur = i + p.lit.length;
                continue;
            }
            const c = String(caps[k++] === undefined ? '' : caps[k - 1]);
            if (c === '') {
                out.push(null);
                continue;
            }
            let i = raw.indexOf(c, cur);
            while (i >= 0 && !(space(raw[i - 1]) && space(raw[i + c.length]))) i = raw.indexOf(c, i + 1);
            if (i < 0) return null;
            const before = expandTabs(raw.slice(0, i));
            const start = Array.from(before).length;
            out.push({ start, end: Array.from(expandTabs(raw.slice(0, i + c.length))).length, rs: i, re: i + c.length });
            cur = i + c.length;
        }
        return out;
    }

    /**
     * pinColumns gives the lines of a table whose rows the heuristic reads
     * in doubt (positionDoubts) the engine's column("HDR") check (ADR 0007,
     * #838): each variable of those lines must sit under its column's
     * header, so a value never passes under another column's name, and a
     * row a line can't read by position is left unmatched. Every variable
     * of such a line is pinned, not only those of the columns in doubt: a
     * value of a column not in doubt can still be read into a pinned
     * column's neighbour once the pinned one moves, and gate 1 clears a
     * row only when every value read from it was checked
     * (positionFailures). Each pinned line is then a group of its own,
     * named as its table's: in one group, TTP reads a table's first row
     * by the last start line that matches it, and a column() that fails
     * drops the row, with every row until one that line reads.
     *
     * A table is pinned only when it is checked to read right: every
     * column has a header text the heuristic's void group ignores, once
     * in each header line, and no data row of the samples holds a header
     * text as a whole word (that row would be read as a header, ADR 0007's
     * limit); and, simulated as the engine reads it, every row of the
     * table is read by exactly one pinned line, by position, and no other
     * sample line the table's lines read is lost. Otherwise the table is
     * left as it was: its rows in doubt still fail position-doubt.
     */
    // A table in doubt, or one with a line of optional cells: such a
    // line reads an unseen row with its value under another column as
    // the column it saw (TTP reads any run of spaces as one gap, #815
    // item 2), so its values are checked by position too (pinColumns).
    // So does a line that skips a column between its first and last (a
    // sparse column: "{{ name }} {{ tx_pkts }} {{ state }}" under NAME
    // RX-PKTS TX-PKTS STATE reads an unseen RX-only row as tx_pkts).
    // (Not every table: a table whose rows sit off their columns the
    // same way is read in order by design, #513, and its values may lie
    // under a neighbour's header with no doubt.) auditedPins is that
    // test: a table it holds that can't be pinned is audited
    // (auditFamily).
    function auditedPins(g, doubtful) {
        if (!g.pin) return false;
        const optional = g.lines.some(tl => tl.parts.some(p => isVar(p) && p.opt));
        const skips = g.lines.some(tl => {
            const order = [...g.pin.heads.keys()];
            const at = [...new Set(tl.parts.filter(isVar).map(p => order.indexOf(g.pin.colOf.get(p.name))))];
            if (at.some(k => k < 0)) return false;
            return at.length > 1 && Math.max(...at) - Math.min(...at) + 1 > at.length;
        });
        return doubtful.has(g) || optional || skips || hiddenCells(g).some(c => !c.plain) || mergedVars([g], g.pin).length > 0;
    }

    // (A hidden column that puts an unpinned table's rows in doubt: one
    // a line runs past, not one after its end (a last column often empty
    // is common); a plain word only where no line's variable reads it by
    // its header text: "Tx" of "Tx Rate" over values under "Rate" alone
    // is that header's, by position, and "Configured" that a line's
    // "speed" leaves out is another line's "configured_speed", #875.)
    const doubtsHidden = c => c.why !== 'end' && (!c.plain || (c.why === 'none' && !c.read));

    // needsPins: a table pinColumns tries to pin, auditedPins' or one a
    // line of which leaves a header word uncovered or a plain hidden word
    // (#875); the latter, when it can't be pinned, is left as it was.
    function needsPins(g, doubtful) {
        return auditedPins(g, doubtful) || (!!g.pin && (hiddenCells(g).length > 0 || uncovered(g)));
    }

    // leftInDoubt: the rows of a table pinColumns leaves in doubt when it
    // can't pin it (auditFamily for auditedPins' tables, and a hidden or
    // merged column or a wide name, #846/#875).
    function leftInDoubt(g, doubtful) {
        return auditedPins(g, doubtful) || (!!g.pin && (hiddenCells(g).some(doubtsHidden) || wideName(g)));
    }

    /**
     * unpinnedDoubts: with the simulation budget run out (#523), no table
     * is pinned (pinColumns) and none is checked: the rows of each table
     * pinColumns would have checked by position are in doubt, so gate 1
     * fails a template that reads one (#878 item 2: two lines of a sparse
     * table, kept in one group, read each other's rows, "eth0 12" as
     * tx_pkts, while gate 1 passed).
     */
    function unpinnedDoubts(ctx, groups) {
        const doubtful = new Set(ctx.doubts.map(d => d.g));
        groups.forEach(g => {
            if (leftInDoubt(g, doubtful)) g.pin.rows.forEach(r => ctx.doubts.push({ L: r.line, g }));
        });
    }

    /**
     * headerDoubts puts in doubt a line read with values that stands over
     * lines no data line reads as their header does (#919 item 2, #831
     * review S2): two or more words, each starting where a word starts in
     * every line of the block right under it, up to a blank line, every
     * one of those lines read by no data line (a void line, rows of
     * placeholders), and no other line of its block, above it, read by its
     * template line. A header with a digit in a word ("Port  Port1
     * State") is no text line, so structure() reads no table under it:
     * over rows of placeholders ("-  -  -") it was read as a record of its
     * own, {port: "Port1"}, with gate 1 passing. Whether it is a header or
     * a line of values is a guess: it is in doubt, by position alone.
     * (Over lines a data line reads it is left as it was: a row over the
     * rows of its table ("admin  full  jun/30/2023" over "1  user1  full
     * jul/18/2023"), the first row of a table printed sideways ("Ports  5
     * 23" over "Port Names  none  none") and a "Name:  Management" line
     * over "Status:  Active" have the same structure as a header over
     * rows, and are valid.)
     */
    function headerDoubts(ctx, groups, all) {
        const by = new Map();
        const groupOf = new Map();
        dataEntries(groups).forEach(({ tl, g }) => {
            groupOf.set(tl, g);
            (tl.src || []).forEach(L => (by.has(L) ? by.get(L).add(tl) : by.set(L, new Set([tl]))));
        });
        all.forEach(lines => lines.forEach((L, i) => {
            if (!by.has(L) || L.kind === 'blank' || !L.tokens || L.tokens.length < 2) return;
            const starts = L.tokens.map(t => t.start);
            const ts = by.get(L);
            // (Each line of the block checked in turn, up to the first
            // that fails: a table's rows stop it at the first row.)
            let j = i + 1;
            for (; j < lines.length && lines[j].kind !== 'blank'; j++) {
                const R = lines[j];
                if (by.has(R) || !R.tokens || !starts.every(st => R.tokens.some(t => t.start === st))) return;
            }
            if (j === i + 1) return;
            // (Its line reads no line above it in the block either: a
            // row of a table over a footer of placeholders is no header.
            // Checked last: the block under it stops most lines first.)
            for (let k = i - 1; k >= 0 && lines[k].kind !== 'blank'; k--) {
                if (by.has(lines[k]) && [...by.get(lines[k])].some(tl => ts.has(tl))) return;
            }
            ts.forEach(tl => ctx.doubts.push({ L, g: groupOf.get(tl) }));
        }));
    }

    /**
     * strayDoubts puts in doubt the rows a group with no header of its
     * own reads with one variable under two columns of the header line
     * nearest above them (#966): rows past a blank line or a "Page 2"
     * line under a table's header, read as a table of their own. Such a
     * table's lines read by order, not position, so a row that leaves a
     * middle cell empty ("e25  59         233086" under "Interface  Port
     * Cost  Vlan") reads its Vlan value as the Cost its other rows hold
     * there, with gate 1 passing. Each value is placed under the header
     * by position alone (columnPass, ADR 0007): a value under no single
     * column of it leaves the row out of the check, so a table of another
     * layout under the header is never put in doubt by it; nor is a row
     * under a header of words one space apart, nor a row not set in the
     * table's columns (its values one space apart, "Gi0/1 abcdefg upxx"
     * under "Port  Vlan  Status  Errors", #966 round 13; or a value that
     * neither starts nor ends where a word of two of the table's rows
     * above it does, or of its one row: a table with no header sized to
     * its own content, #966 round 14). A value that sits under the
     * column after the one next to the column of the value before it,
     * where that value ends less than two columns short of the next
     * column's header start, or that sits past the next column with one
     * raw tab between the two (one field break, never an empty cell), may
     * have been pushed one column right by a cell too
     * wide for its column; by positions alone it is laid out like a row
     * with an empty cell, so it and the values after it are not counted
     * (#966 rounds 15 and 16). The columns are
     * counted block by block (one paragraph of one sample, a line not set
     * in columns, "Page 2", ending a block as a blank line does, #966
     * round 16): one variable under one column
     * in every row of a block is a reading by position, and is left as it
     * was, even where it sits under another column in another sample or
     * paragraph.
     */
    function strayDoubts(ctx, groups, all) {
        const bySample = new Map(all.map(lines => [lines.length ? lines[0].sample : null, lines]));
        const heads = [];
        const walk = gs => gs.forEach(g => {
            if (g.pin && g.pin.heads) {
                const hs = [...new Set([...g.pin.heads.values()].filter(h => h && validHeader(h)))];
                // (A header set in columns, two words two or more spaces
                // apart: "Stateful Obj xmit xerr rcv rerr", words one space
                // apart over "VPN IKE upd 15 0 0 0", lines up nothing by
                // position, and its rows are read as before.)
                const spaced = H => { const ts = tokensOf(expandTabs(H.raw)); return ts.some((t, k) => k > 0 && t.start - ts[k - 1].end >= 2); };
                if (hs.length >= 2) (g.pin.headers || []).forEach(H => H && H.raw !== undefined && spaced(H) && heads.push({ H, hs }));
            }
            walk(g.children || []);
        });
        walk(groups);
        if (!heads.length) return;
        const nearest = L => {
            let best = null;
            heads.forEach(x => {
                if (x.H.sample === L.sample && x.H.index < L.index && (!best || x.H.index > best.H.index)) best = x;
            });
            return best;
        };
        // (The rows of the tables, per sample: a stray row is set in
        // columns only where each of its values starts or ends where a
        // word of the rows of the table above it does, #966 rounds 13
        // and 14.)
        const pinned = new Map();
        dataEntries(groups).forEach(({ tl, g }) => {
            if (tl.pipe || !g.pin) return;
            (tl.src || []).forEach(L => {
                if (!L || L.raw === undefined) return;
                if (!pinned.has(L.sample)) pinned.set(L.sample, new Set());
                pinned.get(L.sample).add(L);
            });
        });
        const tableEdges = (L, H) => {
            const n = new Map();
            let rows = 0;
            (pinned.get(L.sample) || new Set()).forEach(R => {
                if (!(R.index > H.index && R.index < L.index)) return;
                rows++;
                new Set(tokensOf(expandTabs(R.raw)).flatMap(t => ['s' + t.start, 'e' + t.end])).forEach(e => n.set(e, (n.get(e) || 0) + 1));
            });
            // (An edge two of the table's rows share, or the one row's: a
            // column's edge, not one word pushed out of line by a wide
            // cell, which values two to five spaces apart hit by chance.)
            const need = Math.min(2, rows);
            return new Set([...n].filter(([, c]) => c >= need).map(([e]) => e));
        };
        // (A block: the lines of one paragraph of one sample. A table
        // with no header sized to its own content sits at other places
        // in each sample and each paragraph, so one variable is counted
        // under the header's columns block by block, #966 round 14.)
        // (A line not set in columns, no two of its words two or more
        // spaces apart, ends a block as a blank line does: "Page 2"
        // between two such tables, each sized to its own content, lays
        // them out as one table with empty cells, #966 round 16.)
        const inColumns = x => {
            if (x.raw === undefined) return true;
            const ts = tokensOf(expandTabs(x.raw));
            return ts.some((t, k) => k > 0 && t.start - ts[k - 1].end >= 2);
        };
        const paraOf = new Map();
        all.forEach(lines => {
            let p = 0;
            lines.forEach(x => {
                if (x.kind === 'blank') { p++; return; }
                const sep = !inColumns(x);
                if (sep) p++;
                paraOf.set(x, p);
                if (sep) p++;
            });
        });
        const seen = new Map();
        dataEntries(groups).forEach(({ tl, g }) => {
            if (g.pin || tl.pipe || tl.startIndicator) return;
            const vars = tl.parts.filter(isVar);
            if (vars.length < 2) return;
            (tl.src || []).forEach(L => {
                if (!L || L.raw === undefined || !bySample.has(L.sample)) return;
                const at = nearest(L);
                if (!at) return;
                const cells = headerCellsOf(at.H.raw, at.hs);
                if (!cells || cells === 'ambiguous') return;
                const order = [...cells.named.values()].sort((a, b) => a.start - b.start);
                const caps = simMatch(tl, L.raw);
                if (!caps) return;
                const spans = captureSpans(tl, L.raw, caps);
                if (!spans) return;
                const under = spans.map(v => {
                    if (!v) return null;
                    const js = order.map((c, j) => (overlap(v, c) > 0 ? j : -1)).filter(j => j >= 0);
                    return js.length === 1 && cells.others.every(c => overlap(v, c) === 0) ? js[0] : -1;
                });
                if (under.some(j => j === -1)) return;
                // (A row set in the table's columns: its values two or
                // more spaces apart, each starting or ending at an edge
                // of the table above it (where a word of two of its rows
                // starts or ends, or of its one row). Words one space
                // apart, "Gi0/1 abcdefg upxx" under "Port  Vlan  Status
                // Errors", and a block that lines up only with itself or
                // with nothing, are read in order, and are left as they
                // were, #966 rounds 13 and 14.)
                const at2 = spans.filter(Boolean);
                if (at2.some((v, k) => k > 0 && v.start - at2[k - 1].end < 2)) return;
                const block = L.sample + '\u0000' + paraOf.get(L);
                const edges = tableEdges(L, at.H);
                if (!at2.every(v => edges.has('s' + v.start) || edges.has('e' + v.end))) return;
                // (A value that sits under the column after the one next
                // to the column of the value before it, where that value
                // ends less than two columns short of the next column's
                // header start (no room for the two-space gap that sets
                // cells apart), or that sits past the next column with one
                // raw tab between the two (one field break, never an empty
                // cell): a cell too wide for its column may have pushed it
                // and every value after it one column right ("Te1/0/48<TAB>LACP<TAB>up"
                // or "Te1/0/48        LACP    up" under "Mode  Speed  MTU
                // Errors" puts LACP under MTU). By positions alone that row
                // is laid out exactly like a row with an empty cell, so
                // those values are left out of the count, #966 rounds 15
                // and 16.)
                let pushed = -1;
                for (let k = 1, j = 0; k < spans.length && pushed < 0; k++) {
                    if (!spans[k]) continue;
                    const prev = spans[j];
                    if (prev && under[j] !== null && under[k] > under[j] + 1 && ((under[k] === under[j] + 2 && prev.end > order[under[j] + 1].start - 2) || L.raw.slice(prev.re, spans[k].rs) === '\t')) pushed = k;
                    j = k;
                }
                vars.forEach((p, k) => {
                    if (under[k] === null || (pushed >= 0 && k >= pushed)) return;
                    if (!seen.has(g)) seen.set(g, new Map());
                    if (!seen.get(g).has(block)) seen.get(g).set(block, new Map());
                    const per = seen.get(g).get(block);
                    if (!per.has(p.name)) per.set(p.name, new Map());
                    const cols = per.get(p.name);
                    if (!cols.has(under[k])) cols.set(under[k], []);
                    cols.get(under[k]).push(L);
                });
            });
        });
        seen.forEach((blocks, g) => blocks.forEach(per => per.forEach(cols => {
            if (cols.size < 2) return;
            cols.forEach(Ls => Ls.forEach(L => ctx.doubts.push({ L, g })));
        })));
    }

    /**
     * ruleDoubts puts in doubt a row under a header with a rule line that
     * its line reads apart from the rule's columns (#770 item 5). Most
     * often: rows with deeper lines under each ("\tPort Members: …") are
     * read as sections, not by their header, and a two-word name was read as
     * fixed text ("{{ guest }} Guest Access Port …", the name lost and
     * the Id named "guest") or as two values ("Trusted" and "Wifi"), with
     * gate 1 passing; a table read by its header can split one cell
     * ("1087 days, 21:24:36" under "Uptime") too. By positions alone:
     * - the header is a line no data line reads, of two or more words,
     *   right over a rule line of two or more dash runs, each of its
     *   words inside one run and each run holding one of its words or
     *   more: each run is one column (runs of "=" too, and runs split by
     *   a "+" rather than spaces, "----+------", the "+" in no column,
     *   #1002);
     * - its rows are the lines at its indent up to a blank line, a
     *   shallower line, the next rule line of other runs or the header
     *   line right above it (another table's, #999 review), deeper
     *   lines skipped; a rule line of the same runs (a separator rule)
     *   and a line of the header's word spans right above it (the header
     *   repeated, paged output) are skipped, the rows going on in the
     *   same columns (#999 review r999b),
     *   with no tab, each read by
     *   a line of one word per part (simParts' fixed) whose words are
     *   each inside one run, so each part is in one column;
     * - a row is in doubt when its line reads two words side by side in
     *   one run under a one-word header cell as two values (one cell,
     *   two fields), or reads a word in a run as fixed text where
     *   another line of its group reads a word in that run as a value
     *   (a value lost, and the values after it named off), or is a full
     *   row (a word in each run) whose line reads a run as fixed text
     *   only where another full row of its group in the block reads that
     *   run as fixed text only too (a column frozen: "IVL" in each row,
     *   or one line per row, "guest" and "Trusted Wifi"). One such row
     *   alone (a footer, "Total 3") is not in doubt by the last rule;
     *   a footer read in a group with a row of an empty cell can be by
     *   the second, the doubt then naming the footer's line;
     * - a row is read by each line of its groups that matches it; when
     *   some read it with one of these faults and some with none (a
     *   stray line of fixed text built from one row, beside the line
     *   that reads them all), which one the engine takes depends on the
     *   lines' order and the rows around, so the row goes to gate 1
     *   (ctx.ruled, positionFailures): in doubt when the match the
     *   engine's source map gives reads its values, run by run, as only
     *   a faulty line does (#999 review r999b, n11).
     * A header cell of two or more words over one run ("Port State" over
     * "Gi1 up") may be two columns that share a rule, and a row read in
     * its columns is a reading by position: both are left as they were.
     */
    /**
     * joinRead holds the rows sliceRow read with a chunk joined to its
     * cell under a ruled run (#1009), for joinDoubts; set per build.
     */
    let joinRead = null;

    /**
     * joinDoubts (#1009 review r1015b MF2): a line made from rows read with
     * a chunk joined under a ruled run reads its joined value as words
     * with any gaps between them ("spare  49" under Peer's run), so it
     * reads any line of as many chunks: another sample's row its group's
     * lines were not made from, of a table left unread or read by another
     * group ("eth66      77  bravo  id=946", a key=value line's), would
     * give a record read by no column. Where it matches such a line, the
     * rows it was made from are in doubt: gate 1 fails, as it did before
     * the join.
     */
    function joinDoubts(ctx, groups, all) {
        if (!joinRead || !ctx.doubts) return;
        const entries = dataEntries(groups);
        const joins = entries.filter(e => !e.tl.pipe && (e.tl.src || []).some(L => L && joinRead.has(L)));
        if (!joins.length) return;
        const madeIn = new Map(); // sample line → the groups whose lines were made from it
        entries.forEach(e => (e.tl.src || []).forEach(L => {
            if (!L) return;
            if (!madeIn.has(L)) madeIn.set(L, new Set());
            madeIn.get(L).add(e.g);
        }));
        const lines = all.flat().filter(L => L.kind !== 'blank' && L.raw !== undefined);
        const hit = new Set();
        matchMap(joins, lines).forEach((es, L) => es.forEach(e => {
            if (!(madeIn.get(L) || new Set()).has(e.g)) hit.add(e);
        }));
        hit.forEach(e => (e.tl.src || []).forEach(L => L && joinRead.has(L) && ctx.doubts.push({ L, g: e.g })));
    }

    function ruleDoubts(ctx, groups, all) {
        const by = new Map();
        dataEntries(groups).forEach(({ tl, g }) => {
            if (tl.pipe) return;
            (tl.src || []).forEach(L => {
                if (!L || L.raw === undefined) return;
                if (!by.has(L)) by.set(L, []);
                by.get(L).push({ tl, g });
            });
        });
        // (A rule line: two or more runs of "-", or of "=", split by
        // spaces or by a "+" (with spaces or none around it), #1002. Each
        // run is a column; a "+" is a boundary, in no column.)
        const RULE = /^ *(?:-+(?: +| *\+ *)-+(?:(?: +| *\+ *)-+)*|=+(?: +| *\+ *)=+(?:(?: +| *\+ *)=+)*) *$/;
        const runsOf = raw => {
            const out = [];
            const re = /-+|=+/g;
            let m;
            while ((m = re.exec(raw))) out.push({ start: m.index, end: m.index + m[0].length });
            return out;
        };
        all.forEach(lines => lines.forEach((H, i) => {
            const R = lines[i + 1];
            if (!R || by.has(H) || H.kind === 'blank' || !H.tokens || H.tokens.length < 2 || /\t/.test(H.raw) || !RULE.test(R.raw)) return;
            const runs = runsOf(R.raw);
            const runOf = t => runs.findIndex(c => t.start >= c.start && t.end <= c.end);
            const heads = runs.map(() => 0);
            for (const t of simTokens(H.raw).toks) {
                const c = runOf(t);
                if (c < 0) return;
                heads[c]++;
            }
            if (heads.some(n => n === 0)) return;
            const ind = H.raw.match(/^ */)[0].length;
            // (Each row: its line, its group and, per part, its run and
            // whether it is a value.)
            const rows = [];
            // (A rule line of this rule's runs, dash for dash, is this
            // table's: a separator rule or, under a line of the header's
            // word spans, the header repeated (paged output); its rows go
            // on in the same columns, #999 review r999b.)
            const spans = x => simTokens(x).toks.map(t => t.start + ':' + t.end).join(' ');
            const runSpans = x => runsOf(x).map(t => t.start + ':' + t.end).join(' ') + '|' + x.trim()[0];
            const rule = runSpans(R.raw), head = spans(H.raw);
            // (Under a rule of "-" runs split by spaces, the rule lines
            // that go on with the table or end it are those of 63 alone:
            // an "=" line or a "-+-" line there is one of its lines, so
            // the rows below it stay checked, #1003 review r1003a. Under
            // an "=" or "-+-" rule, any rule line of other runs or style
            // ends the rows.)
            const OLD = /^ *-+(?: +-+)+ *$/, brk = OLD.test(R.raw) ? OLD : RULE;
            const same = x => !!x && brk.test(x.raw) && runSpans(x.raw) === rule;
            for (let j = i + 2; j < lines.length && lines[j].kind !== 'blank'; j++) {
                const L = lines[j];
                if (same(L)) continue;
                if (same(lines[j + 1]) && spans(L.raw) === head) {
                    j++;
                    continue;
                }
                // (A rule line of other runs, or the header line right
                // above one, starts another table: its rows are its own,
                // #999 review.)
                if (brk.test(L.raw) || (lines[j + 1] && brk.test(lines[j + 1].raw) && !same(lines[j + 1]))) break;
                const own = L.raw.match(/^[ \t]*/)[0];
                if (/\t/.test(own) || own.length > ind) continue;
                if (own.length < ind) break;
                if (/\t/.test(L.raw) || !by.has(L)) continue;
                const toks = simLine(L.raw).toks;
                const at = toks.map(runOf);
                if (at.some(c => c < 0)) continue;
                // (Each line of its groups that reads it, not only the
                // lines built from it: a stray line built from a row
                // leaves the row to the line that reads the others,
                // fz303.)
                const reads = [];
                by.get(L).forEach(({ g }) => g.lines.forEach(tl => {
                    if (!reads.some(r => r.tl === tl && r.g === g)) reads.push({ tl, g });
                }));
                reads.forEach(({ tl, g }) => {
                    const sp = simParts(tl);
                    if (sp.fixed !== sp.parts.length || sp.parts.length !== toks.length || !simMatch(tl, L.raw)) return;
                    rows.push({ L, j, tl, g, at, vars: sp.parts.map(p => p.lit === undefined) });
                });
            }
            // (The runs a full row, one with a word in each run, reads as
            // fixed text only.)
            const fixedRuns = x => {
                if (new Set(x.at).size !== runs.length) return [];
                return runs.map((_, c) => c).filter(c => x.at.every((d, k) => d !== c || !x.vars[k]));
            };
            // (Per group and run: the lines that read a value in it, and
            // the rows of full rows that read it as fixed text only; so
            // each check is a look-up, not a scan of the rows.)
            const gid = new Map();
            const key = (g, c) => {
                if (!gid.has(g)) gid.set(g, gid.size);
                return gid.get(g) + ':' + c;
            };
            const capt = new Map(), frz = new Map();
            const add = (m, k, v) => { if (!m.has(k)) m.set(k, new Set()); m.get(k).add(v); };
            rows.forEach(x => {
                x.fixed = fixedRuns(x);
                x.at.forEach((c, k) => { if (x.vars[k]) add(capt, key(x.g, c), x.tl); });
                x.fixed.forEach(c => add(frz, key(x.g, c), x.L));
            });
            const capturedElsewhere = (x, c) => {
                const set = capt.get(key(x.g, c));
                return !!set && (set.size > 1 || !set.has(x.tl));
            };
            // (A row's line is in doubt for its group when each line of
            // the group that reads it has a fault. When some do and some
            // don't, which one the engine takes depends on its order and
            // on the rows around (#999 review r999b, n11): the row is
            // left to gate 1, which finds in the engine's source map the
            // values the line it took reads, run by run (ctx.ruled).)
            const sig = x => runs.map((_, c) => x.at.filter((d, k) => d === c && x.vars[k]).length).join(',');
            const faulty = new Map();
            rows.forEach(x => {
                const split = x.at.some((c, k) => k > 0 && c === x.at[k - 1] && heads[c] === 1 && x.vars[k] && x.vars[k - 1]);
                const fixedOff = x.at.some((c, k) => !x.vars[k] && capturedElsewhere(x, c));
                const frozen = x.fixed.some(c => frz.get(key(x.g, c)).size > 1);
                const k = key(x.g, x.j);
                if (!faulty.has(k)) faulty.set(k, { x, bad: new Set(), good: new Set() });
                faulty.get(k)[split || fixedOff || frozen ? 'bad' : 'good'].add(sig(x));
            });
            faulty.forEach(({ x, bad, good }) => {
                if (!good.size) ctx.doubts.push({ L: x.L, g: x.g });
                else {
                    const only = [...bad].filter(s => !good.has(s));
                    if (only.length) ctx.ruled.push({ L: x.L, g: x.g, runs: runs.map(c => [c.start, c.end]), bad: only });
                }
            });
        }));
    }

    /**
     * sparseDoubts puts in doubt a row of a table read into a group of one
     * record (#966): a line no list group's line reads, read by a line of
     * a group of one record with two lines or more, whose nearest line
     * above or below, past blank lines only, is a row of a list group with
     * rows of that line both above and below it in the sample (no line
     * with as many words as its rows between), set in columns (each row
     * has two words two or more spaces apart), and whose
     * words sit at that table's columns, in order, each starting or ending
     * where a word of that column does in its rows (the first at the first
     * column's start), with fewer words than its rows have. (A title, a
     * prompt or a footer, "sw1#", "3" or "Total5", stands before a table's
     * first row or after its last, with rows on one side only, #923 item
     * 5, and is left as it was, even right under the last row: a last row
     * with empty cells is laid out the same, and is read as before,
     * #966 round 13.)
     * It is a row with empty cells ("xxPo9/900" under "Flaps  Status  Type" over rows of three
     * cells, "o6/13          4" between "/0/12  tun  13" and "/0/14  lag
     * 85"), and a group of one record joins it with lines that are no part
     * of it ("Page 2", another such row) with gate 1 passing. By positions
     * and adjacency alone, with tabs at 8-column stops.
     */
    function sparseDoubts(ctx, groups, all) {
        const rowsTls = dataEntries(groups).filter(({ tl, g }) => g.list && !tl.pipe && tl.parts.filter(isVar).length >= 2);
        if (!rowsTls.length) return;
        const isBlank = x => !x || x.kind === 'blank' || !x.raw || !x.raw.trim();
        // (Only a line a group of one record reads together with lines of
        // its own: a one-word row read as a value record on its own, or by
        // a list of such, is a record of its own, #923 item 5, and is left
        // as it was.)
        const joined = dataEntries(groups).filter(({ g }) => !g.list && g.lines.length >= 2);
        if (!joined.length) return;
        all.forEach(lines => {
            const readBy = lines.map(L => (isBlank(L) ? null : rowsTls.find(({ tl }) => simMatch(tl, L.raw)) || null));
            lines.forEach((L, i) => {
                if (readBy[i] || isBlank(L) || !L.tokens || !L.tokens.length) return;
                if (!joined.some(({ tl }) => simMatch(tl, L.raw))) return;
                const near = new Set([-1, 1].map(d => {
                    let j = i + d;
                    while (j >= 0 && j < lines.length && isBlank(lines[j])) j += d;
                    return j >= 0 && j < lines.length ? readBy[j] : null;
                }).filter(Boolean));
                const toks = tokensOf(expandTabs(L.raw));
                const hit = [...near].some(({ tl }) => {
                    const n = tl.parts.filter(isVar).length;
                    if (toks.length >= n) return false;
                    const rowAt = lines.map((x, k) => !!readBy[k] && readBy[k].tl === tl);
                    // (Rows of that line on both sides of it, with no line
                    // as wide as a row between, a header copy over the next
                    // table's rows, "Accounting Servers" over "Idx  Type
                    // ...": a title between two tables is no row of either.)
                    const side = d => {
                        for (let k = i + d; k >= 0 && k < lines.length; k += d) {
                            if (rowAt[k]) return true;
                            if (!isBlank(lines[k]) && tokensOf(expandTabs(lines[k].raw)).length >= n) return false;
                        }
                        return false;
                    };
                    // (Rows on both sides only: a line right after a
                    // table's last row, "sw1#" or "3" before the sample's
                    // end or a blank line, is laid out as a last row with
                    // empty cells is, and is left as it was, #966 round
                    // 13.)
                    if (!side(-1) || !side(1)) return false;
                    const rowToks = lines.filter((x, k) => rowAt[k]).map(x => tokensOf(expandTabs(x.raw)));
                    if (!rowToks.every(ts => ts.length === n) || toks[0].start !== rowToks[0][0].start) return false;
                    // (A table set in columns: each row has two words two
                    // or more spaces apart. Lines of words one space apart,
                    // "132 GigabitEthernet/IEEE 802.3 interface(s)" over
                    // "72 TenGigE", are prose, read as before.)
                    if (!rowToks.every(ts => ts.some((t, k) => k > 0 && t.start - ts[k - 1].end >= 2))) return false;
                    let j = 0;
                    return toks.every(t => {
                        while (j < n && !rowToks.some(ts => ts[j].start === t.start || ts[j].end === t.end)) j++;
                        return j++ < n;
                    });
                });
                if (hit) ctx.doubts.push({ L, g: [...near][0].g });
            });
        });
    }

    function pinColumns(ctx, groups, all) {
        const doubtful = new Set(ctx.doubts.map(d => d.g));
        const bySample = new Map(all.map(lines => [lines.length ? lines[0].sample : null, lines]));
        const voided = new Set(ctx.voidLines.filter(L => ctx.voidTextOf && ctx.voids.has(ctx.voidTextOf.get(L))));
        const families = new Map();
        const audited = new Set();
        groups.forEach(g => {
            if (!needsPins(g, doubtful)) return;
            if (!families.has(g.pin)) families.set(g.pin, []);
            if (auditedPins(g, doubtful)) audited.add(g.pin);
        });
        // (A table a candidate only by #875's reasons, a line that leaves
        // a header word uncovered or a plain hidden word, is left as it
        // was when it can't be pinned: no audit, as before.)
        groups.forEach(g => g.pin && families.has(g.pin) && families.get(g.pin).push(g));
        // (Within the simulation budget, #523: a table the budget runs out
        // on is left as it was, unpinned, and its rows in doubt still fail
        // position-doubt; so is every table after it.)
        families.forEach((fam, pin) => {
            let made = null;
            try {
                made = pinFamily(fam, pin, bySample, voided, all);
                if (!made && audited.has(pin)) auditFamily(ctx, fam, pin, bySample);
                // (A table left unpinned with a variable reading two
                // columns as one, mergedVars: no position check tells an
                // unseen row's cells apart under it, so its rows are in
                // doubt, #846.)
                // (So is one with a name of header words two or more
                // spaces apart, wideName, #875: "name_rx_pkts" over "NAME
                // RX-PKTS" reads a value under either as its own.)
                if (!made && (mergedVars(fam, pin).length || fam.some(g => hiddenCells(g).some(doubtsHidden) || wideName(g)))) fam.forEach(g => pin.rows.forEach(r => ctx.doubts.push({ L: r.line, g })));
            } catch (err) {
                if (!(err instanceof BudgetExceeded)) throw err;
                made = null;
            }
            if (!made) return;
            // (Split into groups of one line after the names are
            // settled, splitPinned.)
            fam.forEach(g => {
                g.lines = made.get(g);
                g.pinned = true;
            });
        });
    }

    /**
     * uncovered (#875) is whether a line of table group g leaves a word of
     * its header line under none of its variables' header texts: a column
     * the line has no cell for, under any name (a plain word, "TXPKTS" or
     * "Configured Speed", as well as a joined one), at its end ("{{ fan }}
     * {{ flaps }}" under "Fan  Flaps  admin_state") or between its cells.
     * Such a line reads an unseen row with a value in that column as the
     * column it saw (TTP reads any run of spaces as one gap), so the table
     * is a pin candidate: pinned, column() turns that row into an
     * unmatched line. Header and variable positions only.
     */
    function uncovered(g) {
        const pin = g.pin;
        if (!pin) return false;
        return pin.headers.some(H => {
            if (!H) return false;
            const x = expandTabs(H.raw);
            const words = tokensOf(x);
            return g.lines.some(tl => {
                if (tl.pipe) return false;
                const spans = [];
                for (const p of tl.parts.filter(isVar)) {
                    const n = pin.colOf.get(p.name);
                    const h = n === undefined ? '' : pin.heads.get(n) || '';
                    const at = h ? wholeWordAt(x, h) : [];
                    // (A name of header words two or more spaces apart,
                    // "native_vlan_errors" over "Native-Vlan      Errors",
                    // reads two header cells as one: a value under either
                    // passes as it.)
                    if (at.length !== 1) return !!h && apart(words, h);
                    spans.push({ start: at[0], end: at[0] + h.length });
                }
                return spans.length > 0 && words.some(w => !spans.some(s => w.start >= s.start && w.end <= s.end));
            });
        });
    }

    /** wideName (#875) is whether a variable of table group g's lines is named for header words two or more spaces apart (apart). */
    function wideName(g) {
        const pin = g.pin;
        if (!pin) return false;
        return pin.headers.some(H => {
            if (!H) return false;
            const words = tokensOf(expandTabs(H.raw));
            return g.lines.some(tl => !tl.pipe && tl.parts.some(p => {
                if (!isVar(p)) return false;
                const n = pin.colOf.get(p.name);
                const h = n === undefined ? '' : pin.heads.get(n) || '';
                return !!h && apart(words, h);
            }));
        });
    }

    /** apart: header text h is header words that stand, in that order, once in words, with two or more spaces between two of them. */
    function apart(words, h) {
        const hw = h.split(' ');
        if (hw.length < 2) return false;
        const at = [];
        for (let k = 0; k + hw.length <= words.length; k++) if (hw.every((t, i) => words[k + i].text === t)) at.push(k);
        return at.length === 1 && hw.some((t, i) => i > 0 && words[at[0] + i].start - words[at[0] + i - 1].end >= 2);
    }

    /**
     * stackHidden (#846) is whether a name word (JOINED_NAME: "TX-PKTS",
     * as emptyNames drops) of a table's first header line has no word of
     * any row under it while header words left and right of it do: a
     * column no sample fills, in a table of several header lines.
     * Header and word positions only.
     */
    function stackHidden(firsts, rows) {
        const rowToks = rows.map(r => tokensOf(expandTabs(r.line.raw)));
        const filled = w => rowToks.some(ts => ts.some(t => overlap(w, t) > 0));
        return firsts.some(H => {
            if (!H) return false;
            const ws = tokensOf(expandTabs(H.raw));
            const fill = ws.map(filled);
            return ws.some((w, k) => JOINED_NAME.test(w.text) && !fill[k] && fill.slice(0, k).some(Boolean) && fill.slice(k + 1).some(Boolean));
        });
    }

    /**
     * mergedVars (#846) is the variables of family fam's lines whose
     * header text, on a header line, holds two header words or more that
     * separate words of the sample rows lie under, one under each and
     * under no other of them: one variable reading two columns
     * ("mtu_tx_pkts" over "9000" under MTU and "65978" under TX-PKTS).
     * Rows count only where their words under the header text line up
     * with its words and have no word past the header line's end.
     * Header and word positions only.
     */
    function mergedVars(fam, pin) {
        const out = [];
        const rowToks = pin.rows.map(r => tokensOf(expandTabs(r.line.raw)));
        fam.forEach(g => g.lines.forEach(tl => tl.parts.forEach(p => {
            if (!isVar(p) || out.includes(p)) return;
            const n = pin.colOf.get(p.name);
            const h = n === undefined ? '' : pin.heads.get(n) || '';
            if (!/\S\s+\S/.test(h)) return;
            const hit = pin.headers.some(H => {
                if (!H) return false;
                const x = expandTabs(H.raw);
                const at = wholeWordAt(x, h);
                if (at.length !== 1) return false;
                const ws = tokensOf(x).filter(w => w.start >= at[0] && w.end <= at[0] + h.length);
                // Only a row whose words under the header text line up
                // with its header words counts: each under one header
                // word, no two under the same one, as cells under
                // columns are, and none starting past the header line's
                // end (a title line over longer rows is no header).
                const span = { start: at[0], end: at[0] + h.length };
                const last = Math.max(...tokensOf(x).map(w => w.end));
                const ones = rowToks.filter(ts => {
                    if (ts.some(t => t.start > last)) return false;
                    const under = ts.filter(t => overlap(span, t) > 0).map(t => ws.filter(w => overlap(w, t) > 0));
                    return under.every(o => o.length === 1) && new Set(under.map(o => o[0])).size === under.length;
                });
                const lone = ws.filter(w => ones.some(ts => ts.some(t => overlap(w, t) > 0 && ws.every(v => v === w || overlap(v, t) === 0))));
                return lone.length > 1 && lone.some(w => JOINED_NAME.test(w.text));
            });
            if (hit) out.push(Object.assign({}, p, { head: h }));
        })));
        return out;
    }

    /**
     * hiddenCells (#846) is, per line of table group g, the header words in
     * the line's range (from its first variable's header cell to its
     * last's, on each header line) that none of its variables fills by
     * position: a name word (JOINED_NAME, as emptyNames drops) under no
     * variable's header text (a header column no sample fills, its name
     * left out, #796), or a leading name word of a
     * variable's header text of several words that no sample row has a
     * word under while a later word of it has one ("TX-PKTS STATE" over
     * "up" under STATE only), or the mirror, a name word after a filled
     * one and before no filled one ("OUT-ERR DROP-PKTS" over values under
     * OUT-ERR only, 'trail'). After the line's last variable, a name word
     * no sample fills and no line's variable reads is 'end': it makes the
     * table a pin candidate but never puts its rows in doubt (a last
     * column often empty is common). Header positions and the rows' word
     * positions only. Returns [{tl, word, why: 'none' | 'lead' | 'trail' | 'end'}].
     */
    function hiddenCells(g) {
        const out = [];
        const pin = g.pin;
        if (!pin) return out;
        const rowToks = pin.rows.map(r => tokensOf(expandTabs(r.line.raw)));
        const filled = w => rowToks.some(ts => ts.some(t => overlap(w, t) > 0));
        // covered: a word some line's variable reads, by its header text.
        const covered = (x, w) => g.lines.some(tl => tl.parts.some(p => {
            if (!isVar(p)) return false;
            const n = pin.colOf.get(p.name);
            const h = n === undefined ? '' : pin.heads.get(n) || '';
            return h && wholeWordAt(x, h).some(a => w.start >= a && w.end <= a + h.length);
        }));
        pin.headers.forEach(H => {
            if (!H) return;
            const x = expandTabs(H.raw);
            const words = tokensOf(x);
            g.lines.forEach(tl => {
                if (tl.pipe) return;
                const vars = tl.parts.filter(isVar);
                const spans = [];
                for (const p of vars) {
                    const n = pin.colOf.get(p.name);
                    const h = n === undefined ? '' : pin.heads.get(n) || '';
                    const at = h ? wholeWordAt(x, h) : [];
                    if (at.length !== 1) return;
                    spans.push({ start: at[0], end: at[0] + h.length });
                }
                if (spans.length < 2) return;
                const lo = Math.min(...spans.map(s => s.start));
                const hi = Math.max(...spans.map(s => s.end));
                words.forEach(w => {
                    if (w.start < lo) return;
                    if (w.end > hi) {
                        // After the line's last column: a name word no
                        // sample fills and no line's variable reads
                        // (a last column no sample fills, its name left
                        // out).
                        if (w.start >= hi && !filled(w) && !covered(x, w)) out.push({ tl, word: w, why: 'end', plain: !JOINED_NAME.test(w.text) });
                        return;
                    }
                    const own = spans.find(s => w.start >= s.start && w.end <= s.end);
                    const plain = !JOINED_NAME.test(w.text);
                    if (!own) return out.push({ tl, word: w, why: 'none', plain, read: covered(x, w) });
                    if (filled(w)) return;
                    const fillAt = (a, b) => words.some(v => v !== w && v.start >= a && v.end <= b && filled(v));
                    if (fillAt(w.end, own.end) && !fillAt(own.start, w.start)) out.push({ tl, word: w, why: 'lead', plain });
                    // The mirror: filled before it in its header text,
                    // never after it ("OUT-ERR DROP-PKTS" over values
                    // under OUT-ERR only).
                    else if (fillAt(own.start, w.start) && !fillAt(w.end, own.end)) out.push({ tl, word: w, why: 'trail', plain });
                });
            });
        });
        return out;
    }

    /**
     * auditFamily marks, in a table pinColumns could not pin, the sample
     * rows a line may read with a one-word value under another column's
     * header (it fails the column rule the engine's column() applies, ADR
     * 0007 as amended 2026-12-12, and overlaps another cell). Gate 1 checks the
     * engine's own reading of each (auditFailures): a value it reads under
     * another column's header is a guess, and the row fails gate 1 as a
     * row in doubt (#815, #838). Each variable's part gets its header text
     * (p.audit) for that check.
     * (Positions and headers only; a value of several words may run under
     * the next header and still be right, so only one-word values count.
     * Lines of table cells only: a literal word ("in interface") is no
     * column.)
     */
    function auditFamily(ctx, fam, pin, bySample) {
        // (Where pinFamily left the table because a sample value touches a
        // neighbour's header, the header texts it found, a derived one
        // included, so that row is marked.)
        const headOf = pin.touchedHeadOf || (p => {
            const n = pin.colOf.get(p.name);
            return n === undefined ? '' : pin.heads.get(n) || '';
        });
        fam.forEach(g => g.lines.forEach(tl => {
            if (tl.pipe || tl.startIndicator || tl.parts.some(p => !isVar(p))) return;
            const vars = tl.parts.filter(isVar);
            const hs = [...new Set(vars.map(headOf))];
            if (!vars.length || hs.some(h => !validHeader(h))) return;
            vars.forEach(p => (p.audit = headOf(p)));
            pin.rows.forEach(r => {
                const L = r.line;
                const caps = simKeep(tl, L.raw);
                if (!caps) return;
                const cells = headerAbove(bySample.get(L.sample) || [], L.index, hs, x => x.raw);
                if (!cells) return;
                const spans = captureSpans(tl, L.raw, caps);
                if (!spans) return;
                const off = vars.some((p, k) => {
                    const v = String(caps[k] === undefined ? '' : caps[k]).trim();
                    if (!spans[k] || v === '' || /\s/.test(v) || columnPass(cells, headOf(p), spans[k])) return false;
                    // (Under no header at all, past its own ("S" right of
                    // "Attrb"), a value is no other column's.)
                    const other = [...cells.named].filter(([h]) => h !== headOf(p)).map(([, c]) => c).concat(cells.others);
                    return other.some(c => overlap(spans[k], c) > 0);
                });
                if (off) ctx.audits.push({ L, g });
            });
        }));
    }

    /** splitPinned makes each line of a group pinColumns pinned a group of its own, of the same name, where the group stood. */
    function splitPinned(groups) {
        for (let i = 0; i < groups.length; i++) {
            const g = groups[i];
            if (!g.pinned || g.lines.length < 2) continue;
            // (A line kept with the line it extends, pinFamily, in its group.)
            const root = tl => (tl.pinWith && g.lines.includes(tl.pinWith) ? root(tl.pinWith) : tl);
            const sets = new Map();
            g.lines.forEach(tl => {
                const r = root(tl);
                if (!sets.has(r)) sets.set(r, []);
                sets.get(r).push(tl);
            });
            if (sets.size < 2 || apartCounts([...sets.values()])) continue;
            const parts = [...sets.values()].map(lines => Object.assign(newGroup(g.name, g.list), { lines, names: g.names, pinned: true }));
            groups.splice(i, 1, ...parts);
            i += parts.length - 1;
        }
    }

    /**
     * apartCounts (#875) is whether line sets of a pinned group, each
     * line of variables of one word each (an optional one: none or one),
     * read rows of word counts no two sets share. TTP then reads each row
     * by the one line of its count, and one group keeps the rows in
     * input order, dropping only a row whose column() fails, as split
     * groups do (their records come group by group). Lines whose counts
     * meet stay split: two lines that read one row lose rows (pinFamily).
     */
    function apartCounts(sets) {
        const ONE = new Set(['int', 'sint', 'float', 'ip', 'prefix', 'mac', 'digit', 'word']);
        const oneWord = p => !p.glue && !p.prefix && !p.suffix && !p.join && !p.rest && (ONE.has(p.type) || (p.type === 're' && !p.re.includes(' ') && !/(?<!\[\^)\\s/.test(p.re)));
        const range = tl => {
            if (tl.pipe || tl.startIndicator || tl.parts.some(p => !isVar(p) || !oneWord(p))) return null;
            return [tl.parts.filter(p => !p.opt).length, tl.parts.length];
        };
        const spans = [];
        for (const lines of sets) {
            const rs = lines.map(range);
            if (rs.some(r => !r)) return false;
            spans.push([Math.min(...rs.map(r => r[0])), Math.max(...rs.map(r => r[1]))]);
        }
        return spans.every((a, i) => spans.every((b, j) => i === j || a[1] < b[0] || b[1] < a[0]));
    }

    function pinFamily(fam, pin, bySample, voided, all) {
        if (fam.some(g => g.children.length)) return null;
        // (No table of "|" cells, however its lines read them: as a pipe
        // line, or the "|" marks as variables of their own ("{{ col1 }}
        // {{ lane }} {{ col3 }}"). A header text can't hold a "|", and a
        // cell's place there is its frame's, not its header word's.)
        if (pin.headers.some(H => H && H.raw.includes('|')) || pin.rows.some(r => r.line.raw.includes('|'))) return null;
        const lines = fam.flatMap(g => g.lines);
        // Every variable of every line names a column with a header text.
        const headOf0 = p => {
            const n = pin.colOf.get(p.name);
            return n === undefined ? '' : pin.heads.get(n) || '';
        };
        // (A column the heuristic found no header text for, its cells
        // running under a neighbour's ("e0a1200" from NAME into RX-PKTS),
        // takes the header word each of its sample values lies under most,
        // the same in every row, as the engine would weigh it; the checks
        // below still hold it to the column rule.)
        const derived = new Map();
        const taken = new Set([...pin.heads.values()].filter(validHeader));
        const words = pin.headers.map(H => {
            const x = expandTabs(H.raw);
            const out = [];
            for (const m of x.matchAll(/\S+/g)) {
                const start = runeCol(x, m.index);
                out.push({ w: m[0], start, end: start + Array.from(m[0]).length });
            }
            return out;
        });
        lines.forEach(tl => tl.parts.forEach(p => {
            if (!isVar(p) || validHeader(headOf0(p)) || pin.colOf.get(p.name) === undefined || derived.has(p.name)) return;
            let pick = null;
            for (const r of pin.rows) {
                for (const t of lines) {
                    const caps = simKeep(t, r.line.raw);
                    if (!caps) continue;
                    const k = t.parts.filter(isVar).findIndex(q => q.name === p.name);
                    if (k < 0) continue;
                    const spans = captureSpans(t, r.line.raw, caps);
                    if (!spans || !spans[k]) continue;
                    const hi = pin.headers.indexOf(pin.headers.filter(H => H.sample === r.line.sample && H.index < r.line.index).pop());
                    if (hi < 0) { pick = ''; continue; }
                    const best = words[hi].map(w => [w.w, overlap(spans[k], w)]).sort((a, b) => b[1] - a[1]);
                    const w = best.length && best[0][1] > 0 && !(best[1] && best[1][1] === best[0][1]) ? best[0][0] : '';
                    pick = pick === null || pick === w ? w : '';
                }
            }
            derived.set(p.name, pick && validHeader(pick) && !taken.has(pick) ? pick : '');
        }));
        const seenDerived = new Map();
        derived.forEach((h, n) => h && seenDerived.set(h, (seenDerived.get(h) || 0) + 1));
        const headOf = p => {
            const h = headOf0(p);
            if (validHeader(h)) return h;
            const d = derived.get(p.name) || '';
            return d && seenDerived.get(d) === 1 ? d : '';
        };
        const plain = p => !p.prefix && !p.suffix && !p.glue && !p.keyName && !p.join && !p.rest && !p.compound && !p.pipe;
        // (One word each: a value of several words may be split elsewhere
        // with each part still under a header of its own, "A Very Long |
        // Description Here" under Name and Status, #816. Position proves
        // the column of a word, not where a cell of words ends.)
        // (A re() of one word: no space, "\\s" or "." outside a negated
        // class such as "[^\\s\\d]".)
        const spaced = re => / |\\s|(?:^|[^\\])\./.test(re.replace(/\\\\/g, '').replace(/\[\^[^\]]*\]/g, ''));
        const oneWord = p => (multiWord(p.type) ? !!p.words && p.words[1] === 1 : p.type !== 're' || !spaced(p.re));
        // (A variable with no header text of its own, a column of names
        // merged across two headers ("rx_pkts_tx_pkts") or one whose cells
        // run under no header, is left as it is; the line's others are
        // pinned, and a line needs one.)
        const pins = p => validHeader(headOf(p));
        if (lines.some(tl => tl.pipe || tl.startIndicator || !tl.parts.some(p => isVar(p) && pins(p)) || !tl.parts.filter(isVar).every(p => plain(p) && (!pins(p) || oneWord(p))))) return null;
        const used = new Set(lines.flatMap(tl => tl.parts.filter(p => isVar(p) && pins(p)).map(headOf)));
        // Each header line is ignored by the void group, holds each header
        // text once, as a whole word, and as written (allowlist v5's
        // ignored-header-text).
        if (pin.headers.some(H => !H || !voided.has(H) || [...used].some(h => !H.raw.includes(h) || wholeWordAt(expandTabs(H.raw), h).length !== 1))) return null;
        // No row holds a header text as a whole word (ADR 0007's limit).
        if (pin.rows.some(r => [...used].some(h => wholeWordAt(expandTabs(r.line.raw), h).length > 0))) return null;
        // The pinned lines, the same text once.
        const pinnedLine = tl => Object.assign({}, tl, { parts: tl.parts.map(p => (isVar(p) ? (pins(p) ? Object.assign({}, p, { column: headOf(p) }) : Object.assign({}, p)) : p)) });
        const seen = new Set();
        const made = new Map(fam.map(g => [g, []]));
        const cand = [];
        fam.forEach(g => g.lines.forEach(tl => {
            const t = pinnedLine(tl);
            const key = renderLine(t);
            if (seen.has(key)) return;
            seen.add(key);
            made.get(g).push(t);
            cand.push(t);
        }));
        // The header line of a row, as the engine finds it for a line's
        // header texts (each pinned line its group's only set): the nearest
        // line above holding them all. A row holding them is a header.
        const headerFor = (L, hs) => headerAbove(bySample.get(L.sample) || [], L.index, hs, x => x.raw);
        const reads = (tl, L) => {
            const caps = simKeep(tl, L.raw);
            if (!caps) return null;
            const vars = tl.parts.filter(isVar);
            const hs = [...new Set(vars.filter(p => p.column).map(p => p.column))];
            const cells = headerFor(L, hs);
            if (!cells) return null;
            const spans = captureSpans(tl, L.raw, caps);
            if (!spans) return undefined;
            // (A sample's value touching a neighbour's header fails the
            // engine's rule, so the table is left in doubt rather than
            // pinned and failing its own samples: the audit, with the
            // header texts found here, marks the row, auditFamily.)
            if (!vars.every((p, k) => !p.column || spans[k] === null || columnPass(cells, p.column, spans[k]))) {
                pin.touchedHeadOf = headOf;
                return null;
            }
            const got = new Map();
            vars.forEach((p, k) => {
                const v = String(caps[k] === undefined ? '' : caps[k]).trim().replace(/\s+/g, ' ');
                if (p.column) got.set(pin.colOf.get(p.name), v);
            });
            return got;
        };
        // A line that reads what another reads with an optional cell left
        // empty ("name tx state" and "name rx? tx state"): the two read a
        // row they both match alike, the same words as the same columns,
        // so they stay one group (splitPinned) and the row is read once.
        const varsOf = tl => tl.parts.filter(isVar);
        const ownerOf = new Map();
        made.forEach((ls, g) => ls.forEach(tl => ownerOf.set(tl, g)));
        const extends_ = (a, b) => {
            if (a === b || a.parts.length !== a.parts.filter(isVar).length || b.parts.length !== b.parts.filter(isVar).length) return false;
            const va = varsOf(a), vb = varsOf(b);
            if (va.length <= vb.length || ownerOf.get(a) !== ownerOf.get(b)) return false;
            let i = 0;
            for (const p of va) {
                if (i < vb.length && vb[i].name === p.name) i++;
                else if (!p.opt) return false;
            }
            return i === vb.length;
        };
        // (Lines kept as one group: those of one group joined by extends_.)
        const up = new Map(cand.map(tl => [tl, tl]));
        const find = tl => (up.get(tl) === tl ? tl : find(up.get(tl)));
        const join = (a, b) => up.set(find(b), find(a));
        cand.forEach(b => cand.forEach(a => extends_(a, b) && join(a, b)));
        // The columns a line's unpinned variables may hold (none, or a
        // merged name's).
        const unpinnedCols = tl => new Set(tl.parts.filter(p => isVar(p) && !p.column).map(p => pin.colOf.get(p.name)).filter(n => n !== undefined));
        // Every row of the table: read by one pinned line, as its cells
        // (or alike by lines kept as one group).
        const rowLines = new Set(pin.rows.map(r => r.line));
        for (const r of pin.rows) {
            const got = [];
            for (const tl of cand) {
                const x = reads(tl, r.line);
                if (x === undefined) return null;
                if (x) got.push({ tl, got: x });
            }
            // (Lines that read a row alike: only a line and one it extends,
            // kept one group. Two others in one group could lose rows: TTP
            // reads a group's first row by the last start line that matches
            // it, and if its column() fails the row is dropped, with every
            // row until one that line reads; in two groups both read it.)
            const full = m => [...m].filter(([, v]) => v !== '');
            const same = (a, b) => full(a).length === full(b).length && full(a).every(([n, v]) => b.get(n) === v);
            if (!got.length || got.some(x => find(x.tl) !== find(got[0].tl) || !same(x.got, got[0].got))) return null;
            // (The pinned columns of the line, as the row's cells; its
            // other cells are read by the line's other variables, a merged
            // name's or one with no header, and gate 1 checks those.)
            const cellOf = n => (r.cells[n] || []).join(' ');
            if ([...got[0].got].some(([n, v]) => cellOf(n) !== v)) return null;
            const pinnedCols = new Set(got[0].got.keys());
            if (Object.keys(r.cells).some(n => cellOf(n) !== '' && !pinnedCols.has(n) && validHeader(pin.heads.get(n) || '') && !unpinnedCols(got[0].tl).has(n))) return null;
        }
        cand.forEach(tl => {
            if (find(tl) !== tl) tl.pinWith = find(tl);
        });
        // No other sample line that a line of the table read (a row of
        // another table, unseen by these) may be read otherwise now: the
        // table is left as it was.
        for (const lines of all) {
            for (const L of lines) {
                if (rowLines.has(L) || voided.has(L) || pin.headers.includes(L) || L.kind === 'blank') continue;
                if (lines.length > 0 && fam.some(g => g.lines.some(tl => simKeep(tl, L.raw)))) return null;
            }
        }
        return made;
    }

    /**
     * readingOf is what line tl reads from sample line raw: {name: value}
     * of its captures that hold a value, spaces collapsed, or null. A cell
     * of dashes only is no value ("-" under "RingNo" or "BridgeNo", IOS
     * "show vlan", #753 review 3).
     */
    function readingOf(tl, raw) {
        const caps = simKeep(tl, raw);
        if (!caps) return null;
        const out = new Map();
        tl.parts.filter(isVar).forEach((p, i) => {
            const v = String(caps[i] === undefined ? '' : caps[i]).trim().replace(/\s+/g, ' ');
            if (v !== '' && !/^-+$/.test(v) && p.name) out.set(p.name, v);
        });
        return out;
    }

    // Units that count, or rate, what a direction word's column may count
    // otherwise (#796): "Rx" may be packets, so "Rx Bytes", "Rx bps" and
    // "Tx pps" are other columns.
    // (Words come from "_"-split names, so no unit here holds a "/".)
    const COUNT_UNIT = /^(?:[kmgt]?(?:bits?|bytes?|bps)|kb|mb|gb|tb|[kmg]?pps)$/i;
    // ("Up" and "Down" too, #804: "Up" may be a rate in packets, so "Up
    // Kbps" and "Down (kbps)" are other columns.)
    const DIRECTION = new Set(['in', 'out', 'up', 'down']);

    /**
     * sameReading: line b reads raw as line a does, or less: each value b
     * reads, a reads too, under a name of the same words or more that
     * adds only a unit ("age" for a's "age_min" is less said, not wrong)
     * or is a near-synonym of it ("proto" for "protocol"; not "rx" for
     * "rx_bytes", nor "port" for "port_id", #796). "age_min" for
     * "age", or "speed" for "duplex", is wrong, and so is "port" for
     * "remote_port" (a word that says a side, #763) and "prefix" for
     * "prefix_len": a word added is another column (#792), so a line of
     * "Prefix" never stands in for one of "Prefix Len", "Mask" for
     * "Mask-Len", nor "poe_priority" for "poe_voltage_poe_priority".
     * strict: names must be the same (two tables in one sample: "port"
     * for "Remote Port" is another column, #753 review 3).
     */
    function sameReading(a, b, raw, strict = false) {
        const x = readingOf(a, raw);
        const y = readingOf(b, raw);
        if (!x || !y) return false;
        // (An "nr" before the other words, a "#" before them, counts
        // them; one after them numbers one, #818: "nr_ent" is no
        // "ent_nr".)
        const words = n => {
            const ws = n.split('_').filter(w => w && !/^\d+$/.test(w));
            return ws.length > 1 && ws[0] === 'nr' && ws.some(w => w !== 'nr') ? ['nr^', ...ws.slice(1)] : ws;
        };
        // (Less said drops no word but a unit, or one nearSynonyms lets
        // go: never a word that says a side, "port" for "Remote Port",
        // #763, nor another word, "prefix" for "Prefix Len", #792. A
        // count or rate unit after a direction word is no unit, #796: "Rx"
        // may count packets, so "rx" for "Rx Bytes" or "Rx bps" is another
        // column; "mtu" for "Mtu (bytes)" is still less said.)
        const unit = (w, ws) => UNIT_WORD.test(w) && !(COUNT_UNIT.test(w) && ws.some(x => DIRECTION.has(SIDE_WORD.get(x))));
        const less = (n, m) => {
            const wn = words(n);
            const wm = words(m);
            // (Words counted: "port_nr" for "port_nr_nr" drops an "nr",
            // "Port #" for "Port ##", another column, #804 review.)
            const left = [...wm];
            if (!wn.every(w => {
                const k = left.indexOf(w);
                return k >= 0 && left.splice(k, 1);
            })) return false;
            const lead = ws => ws[0] === 'nr^';
            const plain = ws => ws.map(w => (w === 'nr^' ? 'nr' : w)).join(' ');
            // (A word said again is no unit of itself, #818: "bytes" for
            // "Bytes Bytes" is another column.)
            return left.every(w => unit(w, wm) && !wn.includes(w)) || (lead(wn) === lead(wm) && nearSynonyms(plain(wn), plain(wm)));
        };
        return [...y].every(([n, v]) => [...x].some(([m, u]) => u === v && (strict ? n === m : less(n, m))));
    }

    /** sameSample: groups g and h (a split's) were made from rows of one sample, both: two tables of one output. */
    function sameSample(g, h) {
        if (!g.split || !h.split) return false;
        const of = new Set([...g.split.rows].map(M => M.sample));
        return [...h.split.rows].some(M => of.has(M.sample));
    }

    /**
     * releaseSplitNames keeps the names of groups a table split made from
     * shifting the names of the groups after them (#753 review): a split
     * group left with no line renders nothing, so it takes no "_<k>"; and
     * the groups a split adds after a table's first take the last
     * suffixes of their base name, so every other group keeps the name it
     * had with no split ("ap_names_2" stays the next table's).
     */
    function releaseSplitNames(groups) {
        const order = [];
        const walk = gs => gs.forEach(g => {
            order.push(g);
            walk(g.children);
        });
        walk(groups);
        const empty = g => g.lines.length === 0 && g.children.length === 0;
        // (Only around groups a split added, live or emptied: the names
        // of others are as base gives them.)
        const baseOf = n => n.replace(/_\d+$/, '');
        const suffix = (n, base) => (n === base ? 1 : n.startsWith(base + '_') && /^\d+$/.test(n.slice(base.length + 1)) ? Number(n.slice(base.length + 1)) : 0);
        const split = order.filter(g => g.split && g.split.added);
        new Set(split.map(g => baseOf(g.name))).forEach(base => {
            const mine = order.filter(g => suffix(g.name, base) > 0).sort((a, b) => suffix(a.name, base) - suffix(b.name, base));
            const extra = g => !!g.split && !!g.split.added;
            const live = mine.filter(g => !empty(g));
            const ordered = live.filter(g => !extra(g)).concat(live.filter(extra));
            ordered.forEach((g, i) => {
                g.name = i === 0 ? base : `${base}_${i + 1}`;
            });
        });
        // A family (tagSplit's) whose group of a name was left with no line
        // gives that name to the next of its live groups, and so on: its
        // names, in order, go to its live groups ("Age (min)" left empty
        // beside "Age": the survivor is "address", not "address_2", #753
        // review 3). Other groups keep theirs.
        const fams = new Map();
        order.filter(g => g.split).forEach(g => {
            if (!fams.has(g.split.fam)) fams.set(g.split.fam, []);
            fams.get(g.split.fam).push(g);
        });
        fams.forEach(gs => {
            if (!gs.some(empty)) return;
            new Set(gs.map(g => baseOf(g.name))).forEach(base => {
                const mine = gs.filter(g => suffix(g.name, base) > 0).sort((a, b) => suffix(a.name, base) - suffix(b.name, base));
                const names = mine.map(g => g.name);
                mine.filter(g => !empty(g)).forEach((g, i) => {
                    g.name = names[i];
                });
            });
        });
    }

    function tableGroup(ctx, t) {
        const header = t.instances[0].header;
        const chunked = !header && chunkColumns(t.instances);
        const drops = emptyNames(t.instances);
        const tabbed = !chunked && tabIndented(t.instances);
        // (Which lines the tab reading read in a table with a header, and
        // in a tabIndented one: heuristicTemplate keeps the reading only
        // for those.)
        const linesOf = it => [].concat(it.headers || it.header || [], it.rows, it.rule || []);
        if (tabReading && tabReading.on && t.instances.every(it => [].concat(it.headers || it.header || []).length)) t.instances.forEach(it => linesOf(it).forEach(L => tabReading.headed.add(lineKey(L))));
        if (tabbed) t.instances.forEach(it => linesOf(it).forEach(L => tabReading.read.add(lineKey(L))));
        const cols = chunked || t.instances.map(it => tableColumns(it.headers || it.header, it.rows, it.rule, drops.get(it), tabbed));
        // (A stack's last line of words: a line of "#" marks under it is
        // no layout of cells, #818.)
        const headOf = it => (Array.isArray(it.headers) ? it.headers.filter(h => !markLine(h)).pop() : it.header);
        // Instances whose columns keep names of their own (a header of
        // other words, not renamed to the first's below) are tables of
        // their own: in one group, a line made from one table's rows could
        // read the other's rows under its names ("Port Name Status Vlan"
        // and "Port Speed Duplex Type" in one sample, #694).
        // (A header of the same words is the same table, whatever columns
        // its rows give it.)
        if (header && t.instances.length > 1) {
            const text = it => [].concat(it.headers || it.header).map(h => h.tokens.map(x => x.text).join(' ')).join('\n');
            const renamed = (c, i) => (text(t.instances[i]) === text(t.instances[0]) && !wordsMoved(cols[0], c)) || renamesInPlace(headOf(t.instances[0]), headOf(t.instances[i]), cols[0], c);
            const byNames = new Map();
            cols.forEach((c, i) => {
                const k = (renamed(c, i) ? cols[0] : c).names.join(',');
                if (!byNames.has(k)) byNames.set(k, []);
                byNames.get(k).push(t.instances[i]);
            });
            if (byNames.size > 1) {
                // (Each group made is tagged with the split, fam, and the
                // rows it was made from: no line of one may stand in for
                // another's, anchorLines, and a row another's line can read
                // is in doubt, splitDoubts, #753 review.)
                const fam = {};
                return [].concat(...[...byNames.values()].map((instances, n) => {
                    const made = [].concat(tableGroup(ctx, { order: t.order, instances }));
                    const rows = new Set(instances.flatMap(it => it.rows));
                    // (added: a group the split adds to the table's first.)
                    made.forEach(g => {
                        g.split = { fam, rows, head: headOf(instances[0]), cols: cols[t.instances.indexOf(instances[0])], added: n > 0 };
                    });
                    return made;
                }));
            }
        }
        // Rows whose reading by position is a guess (a value moved off its
        // column, or one that may have overflowed into the next, #513)
        // give no line and no column type. Their reading is never taken
        // from a line of the other rows either (checked below).
        // Every row in doubt is recorded (ctx.doubts): checkCandidate fails
        // a template that reads one, whatever line reads it (#513). When
        // every row of the table is in doubt, they still give its lines.
        const doubted = [];
        // (Recorded with the table's group: a table left out of the
        // template, its lines read otherwise, has no rows in doubt.)
        const mine = [];
        cols.forEach(c => c.rows.forEach(r => r.doubt && mine.push(r.line)));
        if (!cols.every(c => c.rows.every(r => r.doubt))) {
            cols.forEach(c => {
                const out = c.rows.filter(r => r.doubt);
                if (out.length === 0) return;
                doubted.push(...out.map(r => ({ r, c })));
                c.rows = c.rows.filter(r => !out.includes(r));
            });
        }
        // The same number of columns as the first sample's: its names, when
        // the two headers hold the same words, or the same cells in the same
        // order with one renamed at most (renamesInPlace; #513: never by count
        // alone).
        // Under the same header line, its words where the first sample's
        // are, a sample whose rows leave a header word empty that the
        // first sample's rows fill, and whose columns are named from other
        // header words than the first's in their places, has other columns
        // (#801): "RX-PKTS TX-PKTS STATE" one space apart, over RX values
        // in one sample ("rx_pkts") and TX values in the other
        // ("rx_pkts_tx_pkts"), is no rename, and its rows keep their names.
        // (A column under no header word, "col3", still takes the first's;
        // so do rows of every column, whatever their alignment, and a
        // header that moved, whose words a column's values may meet
        // otherwise, #594.)
        const sameLine = (a, b) => a && b && a.raw.trimEnd() === b.raw.trimEnd();
        const fallback = n => /^col\d+(?:_\d+)?$/.test(n);
        // filled(c, H): H's word indexes some row of c has a word over.
        const filled = (c, H) => {
            const out = new Set();
            tokensOf(H.raw).forEach((w, k) => c.rows.some(r => r.line.tokens.some(x => overlap(w, x) > 0)) && out.add(k));
            return out;
        };
        const otherColumns = (c, i) => {
            const H = headOf(t.instances[0]);
            if (!header || !sameLine(H, headOf(t.instances[i + 1]))) return false;
            if (!c.names.some((n, k) => n !== cols[0].names[k] && !fallback(n) && !fallback(cols[0].names[k]))) return false;
            const words = tokensOf(H.raw).length;
            if (c.rows.every(r => r.line.tokens.length >= words)) return false;
            const mine = filled(c, H);
            return [...filled(cols[0], H)].some(k => !mine.has(k));
        };
        cols.slice(1).forEach((c, i) => {
            if (c.names.length !== cols[0].names.length) return;
            if (header && !renamesInPlace(headOf(t.instances[0]), headOf(t.instances[i + 1]), cols[0], c)) return;
            if (otherColumns(c, i)) return;
            const to = new Map(c.names.map((n, k) => [n, cols[0].names[k]]));
            c.names = cols[0].names;
            if (c.wide) c.wide = new Set([...c.wide].map(n => to.get(n)));
            if (c.joinWide) c.joinWide = new Set([...c.joinWide].map(n => to.get(n)));
            c.rows.concat(doubted.filter(d => d.c === c).map(d => d.r)).forEach(r => {
                r.cells = Object.fromEntries(Object.entries(r.cells).map(([n, v]) => [to.get(n), v]));
                if (r.unsure) r.unsure = new Set([...r.unsure].map(n => to.get(n)));
            });
        });
        // A mark glued to some rows' first value is a field of its own
        // (#600 item 4: markFlags).
        // (Header-less tables too, #878 item 1: by positions alone.)
        markFlags(cols);
        const firstName = cols[0].names[0];
        // (A header of two or more cells that isn't text: a sentence over
        // lines read as rows, "Configured speed auto, actual unknown", has
        // no columns to judge them by, #594.)
        const columned = header && headerCells(header).length >= 2 && !sentences(header);
        const g = newGroup(groupName(ctx, header ? plural(firstName) : 'rows'), true);
        if (ctx.doubts) mine.forEach(L => ctx.doubts.push({ L, g }));
        // (Each variable's column, by its name, for pinColumns, #838.)
        const colOf = new Map();
        // A headerless table united from runs of other shapes (#520) has
        // one set of columns per shape: each set's columns get their types,
        // literals and names from its own rows. A header's columns are one
        // set: a column renamed or added in another version is still the
        // header's.
        const sets = new Map();
        cols.forEach((c, i) => {
            // (A headerless instance's set is its rows' shape, rowShape,
            // when read by its own columns: two shapes of one word count
            // are two sets.)
            c.set = header ? '' : chunked ? 'chunks' : t.instances[i].setKey || '';
            const k = c.set + '|' + (header ? '' : c.names.join(','));
            if (!sets.has(k)) sets.set(k, []);
            sets.get(k).push(c);
        });
        // Shapes whose columns line up with no other shape's by kind are
        // tables of their own (#520): another group each, as runs of one
        // shape were before they were united.
        let rest = [];
        if (!header && !chunked && sets.size > 1) {
            const clusters = alignSets([...sets.values()]);
            const own = clusters.find(cl => cl.some(set => set.includes(cols[0])));
            rest = clusters.filter(cl => cl !== own).map(cl => {
                const mine = new Set(cl.flat());
                return { order: Math.min(...cl.flat().map(c => cols.indexOf(c))), instances: t.instances.filter((it, i) => mine.has(cols[i])) };
            }).sort((a, b) => a.order - b.order);
            if (rest.length) {
                const mine = new Set(own.flat());
                const keep = cols.filter(c => mine.has(c));
                cols.splice(0, cols.length, ...keep);
                [...sets.keys()].forEach(k => {
                    if (!own.includes(sets.get(k))) sets.delete(k);
                });
            }
        }
        if (header) sets.forEach(set => columnTypes([set], header));
        else columnTypes([...sets.values()], header);
        const typeOf = (r, n) => r.col.types.get(n);
        const litOf = (r, n) => r.col.lits.get(n);
        // Under a header, a cell's words are one space apart, so a cell
        // never runs across two or more spaces; a line can read a row two
        // ways only where cells touch (one space between them, "a-full
        // a-1000 1000BaseSX SFP") or a cell overflowed (wide, #513). Of
        // such columns, the one whose cells vary most in word count (flex)
        // takes as many words as there are; every other one is pinned to
        // its row's word count, so a line reads each row it matches one way
        // only, and a value never moves into the next column. Rows whose
        // cells hold other word counts are lines of their own.
        let flex = null;
        const touching = new Set();
        // (A table drawn with "|" borders that the "|" reader left to this
        // one, #683, keeps its old reading: its borders aren't cells.)
        const fixed = header && !cols.some(c => c.rows.some(r => /(?:^|\s)\||\|(?:\s|$)/.test(r.line.raw)));
        if (fixed) {
            const counts = new Map();
            cols.forEach(c => c.rows.forEach(r => {
                // (The cells' words are the row's words, in order.)
                let at = 0;
                let prev = null;
                c.names.forEach(n => {
                    const v = r.cells[n];
                    if (!v) return;
                    const first = r.line.tokens[at];
                    at += v.length;
                    const last = r.line.tokens[at - 1];
                    if (prev && first && prev.tok && first.start - prev.tok.end === 1) {
                        touching.add(prev.n);
                        touching.add(n);
                    }
                    prev = { n, tok: last };
                    if (!multiWord(typeOf(r, n))) return;
                    if (!counts.has(n)) counts.set(n, new Set());
                    counts.get(n).add(v.length);
                });
            }));
            // (A column wide by a chunk joined under a ruled run, #1009,
            // with a column of several words after it, would run on into
            // that column's words across the gap: then no column is flex,
            // and each keeps its row's word count.)
            const joinedOn = n => cols.some(c => c.joinWide && c.joinWide.has(n) && c.names.slice(c.names.indexOf(n) + 1).some(m => c.rows.some(r => r.cells[m] && multiWord(typeOf(r, m)))));
            const noFlex = [...counts.keys()].some(joinedOn);
            counts.forEach((set, n) => {
                if (cols[0].types.get(n) === 'wide') touching.add(n);
                if (!touching.has(n) || noFlex) return;
                // (Of as many word counts, the later column: a line's
                // last cell takes the rest of it.)
                if (flex === null || set.size >= counts.get(flex).size) flex = n;
            });
        }
        const pinned = fixed ? (r, n) => n !== flex && touching.has(n) && multiWord(typeOf(r, n)) : () => false;
        const pinKey = (r, order) => order.filter(n => pinned(r, n)).map(n => `${n}=${r.cells[n].length}`).join(',');
        // One template line per shape: the indent and the first and last
        // columns a row has (#513). A column between them that some row of
        // the shape leaves empty is optional, so rows with empty cells are
        // no table of their own. The first and last column can't be
        // optional: the line's indent and its end are where they are.
        const shapes = new Map();
        const all = [];
        const setOf = new Map(); // row → its set and its sample's column names
        // Two sparse partners (#815): columns that each hold a value in a
        // row where the other holds none ("RX-PKTS" filled and "TX-PKTS"
        // empty in one row, the other way round in another). A line with
        // an optional cell for one reads an unseen row of the other as the
        // column it saw (TTP reads any run of spaces as one gap), and only
        // value kinds keep it from the samples' rows. So a row's line has
        // exactly the partners the row fills: such lines have no optional
        // part, and the lines that read each other's rows are in doubt
        // (lookalikeRows). A column that is never empty where another is
        // filled ("TX-PKTS" sparse beside an "RX-PKTS" always filled) has
        // no partner: its line keeps the optional cell.
        // (A column at either end of the table is no partner, #815 review
        // round 2: "NAME RX-PKTS MTU TX-PKTS" with TX-PKTS last would
        // split into "{{ rx_pkts }} {{ mtu }}" and "{{ mtu }} {{ tx_pkts
        // }}", lines that end on other columns, told apart only by kinds,
        // that read an unseen "e7  123456789012  9000" as mtu and
        // tx_pkts; base's lines, a row ending elsewhere on a line of its
        // own, stand. Its optional cell is a leftover for #691.)
        const partnered = new Set();
        if (header) {
            const pairs = new Set();
            cols.forEach(c => c.rows.forEach(r => c.names.forEach(n => {
                if (!r.cells[n] || n === c.names[0] || n === c.names[c.names.length - 1]) return;
                c.names.forEach(m => m !== n && m !== c.names[0] && m !== c.names[c.names.length - 1] && !r.cells[m] && pairs.add(`${n}\u0000${m}`));
            })));
            pairs.forEach(p => {
                const [n, m] = p.split('\u0000');
                if (pairs.has(`${m}\u0000${n}`)) partnered.add(n);
            });
        }
        const partnersOf = r => r.col.names.filter(n => partnered.has(n) && r.cells[n]).join(',');
        cols.forEach(c => c.rows.forEach(r => {
            setOf.set(r, `${c.set}|${c.names.join(',')}`);
            const at = c.names.map((n, k) => (r.cells[n] ? k : -1)).filter(k => k >= 0);
            if (at.length === 0) return;
            all.push(r);
            // (Samples whose columns differ keep their own lines.)
            const key = `${r.line.indent}|${r.markRe || ''}|${c.set}|${c.names.join(',')}|${at[0]}|${at[at.length - 1]}|${pinKey(r, c.names.filter(n => r.cells[n]))}|${partnersOf(r)}`;
            if (!shapes.has(key)) shapes.set(key, { indent: r.line.indent, names: c.names.slice(at[0], at[at.length - 1] + 1), rows: [] });
            shapes.get(key).rows.push(r);
        }));
        const lineOf = (indent, names, rows) => {
            const order = names.filter(n => rows.some(r => r.cells[n]));
            const parts = order.map(n => {
                const lit = litOf(rows[0], n);
                const w = rows[0].col.wraps && rows[0].col.wraps.get(n);
                // (Literal text keeps the text glued around it, #519.)
                if (lit !== undefined) return { lit: w ? w.pre + lit + w.suf : lit };
                const p = { name: uniqueNameOnce(g, n), type: typeOf(rows[0], n) };
                if (!rows.every(r => r.cells[n])) p.opt = true;
                // (On a line of rows with an empty first cell, #966, an
                // optional number drops to_int as on any line: a lead row
                // leaves a cell empty only where the row above it does, so
                // the column is optional on that row's line too, and the
                // two lines read it alike, #1038 review r1038a.)
                if (!p.opt && pinned(rows[0], n)) {
                    const k = rows[0].cells[n].length;
                    if (rows.every(r => r.cells[n].length === k)) p.words = [k, k];
                }
                if (w && w.pre) p.prefix = w.pre;
                if (w && w.suf) p.suffix = w.suf;
                colOf.set(p.name, n);
                return p;
            });
            // (The mark of a marked row, markFlags, is captured glued
            // before its first value.)
            if (rows[0].mark && parts.length && parts[0].lit === undefined) {
                parts[0].glue = true;
                parts.unshift({ name: uniqueNameOnce(g, rows[0].markName), type: 're', re: rows[0].markRe });
                return { indent, parts, src: rows.map(r => r.line), rows, cols: [rows[0].markName].concat(order) };
            }
            return { indent, parts, src: rows.map(r => r.line), rows, cols: order };
        };
        // An optional cell must not shift the values after it (#513): an
        // optional part tried first with a value takes the next column's
        // ("name=notconnect, status=1"), and a line with optional parts
        // also reads rows of narrower shapes ("duplex=8, type=a-1000"). A
        // line's own rows that it misreads go on a line of their exact
        // columns; a row of another line it misreads sends the rows that
        // left the skipped columns empty there too. Those lines have no
        // optional parts: two of one word count are a double match gate 1
        // reports, not a shift.
        const lines = [...shapes.values()].map(sh => lineOf(sh.indent, sh.names, sh.rows));
        const exact = new Map();
        const toExact = r => {
            const present = r.col.names.filter(n => r.cells[n]);
            const key = `${r.line.indent}|${r.markRe || ''}|${r.col.set}|${present.join(',')}|${pinKey(r, present)}`;
            if (!exact.has(key)) exact.set(key, { indent: r.line.indent, names: present, rows: [] });
            exact.get(key).rows.push(r);
        };
        // Rows sliced at other columns (another sample's) aren't judged:
        // their cells are another reading, not the right one.
        // A row of a headerless table's other shape (#520) that a line
        // matches is misread: its own shape's line must win it.
        const misread = (tl, r) => {
            if (setOf.get(r) !== setOf.get(tl.rows[0])) {
                // Under a header (#594), a row of another sample's columns
                // is judged by its cells' names, the header's in both,
                // when its columns are named as the line's: a line that
                // reads its port, status and vlan as port, name and status
                // misreads it.
                if (columned && r.col.names.every(n => tl.rows[0].col.names.includes(n))) return judge(tl, r);
                if (header) return null;
                return simMatch(tl, r.line.raw) === null ? null : [];
            }
            return judge(tl, r);
        };
        const judge = (tl, r) => {
            const caps = simMatch(tl, r.line.raw);
            if (caps === null) return null;
            const vars = tl.parts.map((p, k) => (p.lit === undefined ? tl.cols[k] : null)).filter(n => n !== null);
            const extra = Object.keys(r.cells).some(n => !tl.cols.includes(n));
            const bad = extra || vars.some((n, k) => caps[k] !== (r.cells[n] || []).join(' '));
            return bad ? vars.filter((n, k) => caps[k] === '') : null;
        };
        if (!(budget && budget.out)) {
            for (let li = 0; li < lines.length; li++) {
                let tl = lines[li];
                for (let changed = true; changed && tl.parts.some(p => p.opt);) {
                    changed = false;
                    const own = tl.rows.filter(r => misread(tl, r) !== null);
                    const skipped = new Set();
                    all.forEach(r => {
                        if (tl.rows.includes(r)) return;
                        const m = misread(tl, r);
                        if (m) m.forEach(n => skipped.add(n));
                    });
                    const out = new Set(own.concat(tl.rows.filter(r => [...skipped].some(n => tl.cols.includes(n) && !r.cells[n]))));
                    if (out.size === 0) break;
                    out.forEach(toExact);
                    const keep = tl.rows.filter(r => !out.has(r));
                    tl = lines[li] = keep.length ? lineOf(tl.indent, tl.cols, keep) : null;
                    changed = tl !== null;
                }
            }
        }
        // Lines with the same parts are one.
        const byKey = new Map();
        lines.filter(Boolean).concat([...exact.values()].map(e => lineOf(e.indent, e.names, e.rows))).forEach(tl => {
            const key = tl.indent + '|' + tl.parts.map(p => (p.lit !== undefined ? '=' + p.lit : `${p.name}:${p.type}${p.opt ? '?' : ''}${p.words ? p.words.join('-') : ''}`)).join(' ');
            if (byKey.has(key)) byKey.set(key, lineOf(tl.indent, tl.cols, byKey.get(key).rows.concat(tl.rows)));
            else byKey.set(key, tl);
        });
        // The widest lines first: of two lines of the group that match one
        // sample line, TTP keeps the first in an open record of the group.
        const final = [...byKey.values()].sort((a, b) => b.cols.length - a.cols.length);
        // Under a header, the kinds of value a column holds (#594): a line
        // that misreads a row reads it a column off ("status=1" for a row
        // with no name), so its columns that hold no digit in any row take
        // only words with no digit. A row with an empty cell is then read
        // by its own line, not shifted into the empty column.
        // In a fixed-width header table, the column kinds also hold on
        // every line with an optional cell or a cell of several words
        // (#513): a line can't see where a column starts, so a row of an
        // unseen sample with an empty cell reads a column off unless the
        // kinds stop it ("name=notconnect, status=1").
        // (A line the sparse partners split, #815, stands for base's line
        // of optional cells: it reads unseen rows as that line did.)
        final.forEach(tl => {
            if (final.some(o => o !== tl && splitPair(tl, o, partnered))) tl.split = true;
        });
        if (columned && !(budget && budget.out)) narrowKinds(final, all, misread, fixed ? t.instances.map(it => it.header).filter(Boolean) : null);
        // Two cells next to each other can misread a row of their own line:
        // the first, greedy, takes the next one's words ("Slow periodic
        // Collecting" | "distributing", #515). In a table of single-spaced
        // values (tableColumns' spaced), such a line's cells take their own
        // values' word counts.
        if (!(budget && budget.out) && cols.some(c => c.spaced)) {
            final.forEach(tl => {
                if (!tl.rows.some(r => misread(tl, r) !== null)) return;
                tl.parts.forEach((p, k) => {
                    if (p.type !== 'cell') return;
                    const counts = tl.rows.map(r => (r.cells[tl.cols[k]] || []).length).filter(c => c > 0);
                    if (counts.length) p.words = [Math.min(...counts), Math.max(...counts)];
                });
            });
        }
        const headAt = new Map(cols.map((c, i) => [c, headOf(t.instances[i])]));
        const lookalike = header && !(budget && budget.out) ? lookalikeRows(final, r => headAt.get(r.col) || null, partnered) : [];
        const apart = orderLines(final, all, misread);
        // A row in doubt that a line reads otherwise than by position, in
        // any column ("spare", "20" for "spare 20" over an empty Vlan), or
        // any line reads when sliceRow read it off its columns,
        // gets a line of its own words in the group set apart, so gate 1
        // reports the double match: its reading is never taken in
        // silence. A row in doubt no line reads is left unmatched.
        const own = [];
        if (!(budget && budget.out)) {
            doubted.forEach(({ r, c }) => {
                const raw = r.line.raw.trimEnd();
                const misled = final.some(tl => {
                    const caps = simMatch(tl, raw);
                    if (caps === null) return false;
                    // (A row sliceRow read off its columns has no reading
                    // to hold a line to: any line that reads it is a guess.)
                    if (!r.unsure) return true;
                    const got = new Map();
                    tl.parts.forEach((p, k) => p.lit === undefined && got.set(tl.cols[k], caps[got.size]));
                    return c.names.some(n => (got.get(n) || '') !== (r.cells[n] || []).join(' '));
                });
                if (!misled) return;
                // (The passes that settle double matches leave this sample
                // line alone: both readings stay, for gate 1 to report.)
                r.line.inDoubt = true;
                const names = c.names.filter(n => r.cells[n]);
                const parts = names.map(n => {
                    const v = r.cells[n];
                    // (A cell of words one space apart is a cell; else wide.)
                    const multi = r.line.raw.includes(v.join(' ')) ? 'cell' : 'wide';
                    const p = { name: uniqueNameOnce(g, n), type: v.length > 1 ? multi : colType([tokType(v[0])]) };
                    if (v.length > 1) p.words = [v.length, v.length];
                    colOf.set(p.name, n);
                    return p;
                });
                const tl = { indent: r.line.indent, parts, src: [r.line], rows: [r], cols: names };
                if (simMatch(tl, raw) !== null && !own.some(x => renderLine(x) === renderLine(tl))) own.push(tl);
            });
        }
        // A row another line reads with a value under a column the row has
        // nothing under (lookalikeRows, #801) is in doubt: gate 1 fails if
        // any line reads it, so its value never passes under the other
        // column's name. (The later passes still shape the lines as
        // before: a row no line reads fails gate 1 too.)
        const doubtIn = grp => ctx.doubts && lookalike.forEach(r => ctx.doubts.push({ L: r.line, g: grp }));
        doubtIn(g);
        const lineOut = tl => ({ indent: tl.indent, parts: tl.parts, src: tl.src });
        final.filter(tl => !apart.has(tl)).forEach(tl => g.lines.push(lineOut(tl)));
        // (When every line is set apart, they are the group's own lines.)
        if (g.lines.length === 0) final.forEach(tl => g.lines.push(lineOut(tl)));
        if (g.lines.length > 1) g.lines.forEach(markStart);
        // What pinColumns needs to check a value's column by its header
        // (#838): each column's header text, the same in every instance's
        // one-line header (else none), the header lines and every row.
        if (header && !chunked && t.instances.every(it => !Array.isArray(it.headers) || it.headers.length === 1)) {
            const heads = new Map();
            cols.forEach(c => c.names.forEach((n, k) => {
                const h = c.heads ? c.heads[k] : '';
                heads.set(n, heads.has(n) && heads.get(n) !== h ? '' : h);
            }));
            g.pin = {
                heads,
                colOf,
                headers: t.instances.map(it => (Array.isArray(it.headers) ? it.headers[0] : it.header)),
                rows: cols.flatMap(c => c.rows).concat(doubted.map(d => d.r)),
            };
        } else if (header && ctx.doubts && t.instances.some(it => Array.isArray(it.headers) && it.headers.length > 1)) {
            // A table under a header of several lines has no column()
            // check (pinColumns needs one header line). If a name word of
            // its first header line, between two that rows fill, has no
            // row's word under it (stackHidden), an unseen row's value
            // there is read under a neighbour's name: its rows are in
            // doubt, so gate 1 fails (#846; a sample row taken as a
            // second header line, "ethaa  up" under NAME and STATE).
            const rows = cols.flatMap(c => c.rows).concat(doubted.map(d => d.r));
            const firsts = t.instances.map(it => (Array.isArray(it.headers) ? it.headers[0] : it.header));
            if (stackHidden(firsts, rows)) {
                rows.forEach(r => ctx.doubts.push({ L: r.line, g }));
            }
        }
        // (The other shapes' tables follow, each a group of its own.)
        const withRest = out => (rest.length ? [].concat(out, ...rest.map(sub => tableGroup(ctx, sub))) : out);
        // When every line is set apart, no order reads each row by the
        // line it was sliced for: each line reads another's row off its
        // columns ("SPF algorithm | executed 35480 times" under a line of
        // a two-word first cell, #916 item 2). The rows the line TTP
        // keeps misreads are in doubt, so gate 1 fails rather than a value
        // going under another column's name in silence.
        if (apart.size > 0 && apart.size === final.length && own.length === 0 && ctx.doubts) {
            apart.misread.forEach(r => ctx.doubts.push({ L: r.line, g }));
        }
        if ((apart.size === 0 || apart.size === final.length) && own.length === 0) return withRest(g);
        // Lines no order keeps from misreading a row are a group of their
        // own, so gate 1 reports the double match rather than the values
        // shifting in silence; so are the lines of rows in doubt (above).
        const g2 = newGroup(groupName(ctx, header ? plural(firstName) : 'rows'), true);
        g2.names = new Set(g.names);
        g2.pin = g.pin;
        doubtIn(g2);
        if (apart.size !== final.length) final.filter(tl => apart.has(tl)).forEach(tl => g2.lines.push(lineOut(tl)));
        own.forEach(tl => g2.lines.push(Object.assign(lineOut(tl), { doubt: true })));
        if (g2.lines.length > 1) g2.lines.forEach(markStart);
        return withRest(g.lines.length ? [g, g2] : g2);
    }

    /**
     * markFlags splits a mark glued to the first value of some rows of a
     * header table off it (#600 item 4): "*Gi0/1" among " Gi0/2" rows, the
     * mark in the space before the column. Read as part of the value, it
     * made "*Gi0/1" a port no other output names so. The mark ("*", "#",
     * ">", "+" or "!", one character, then a letter or digit; "+" before
     * a digit only beside another mark, else it is a number's sign) is the
     * row's flag: a field of its own (flag), captured glued before the
     * value. It needs rows with no mark whose line is indented one more
     * space than the marked rows' (their first value starts where the
     * marked value's does after its mark), in any sample of the table, so a
     * value that starts with the character in every row stays whole. The
     * marks of one table are one field with one pattern of them all
     * ("[*>]"), so each marked row's line reads any of them (review of
     * #754: two marks gave "{{ flag | re("\\*") }}{{ flag }}"). A
     * header-less table's first values take a mark the same way (#878
     * item 1). (A mark glued to a later value stays on it: a line with no
     * mark reads the marked row too, TTP reading any run of spaces as
     * one gap, review of #899.)
     */
    function markFlags(cols) {
        const firstOf = (r, c) => c.names.find(n => r.cells[n] && r.cells[n].length);
        const marked = [];
        const plain = new Set();
        cols.forEach(c => c.rows.forEach(r => {
            const n = firstOf(r, c);
            if (!n) return;
            const v = r.cells[n][0];
            const t0 = r.line.tokens[0];
            if (/^[*#>+!][A-Za-z0-9]/.test(v) && t0 && t0.text === v && t0.start === r.line.indent.length) marked.push({ r, c, n });
            else if (!/^[*#>+!]/.test(v)) plain.add(r.line.indent.length);
        }));
        let taken = marked.filter(({ r }) => plain.has(r.line.indent.length + 1));
        // (A "+" before a digit is a number's sign, "+10" over " 10", unless
        // another mark of the table is no sign: "*1", "+2", " 3".)
        const sign = ({ r, n }) => /^\+\d/.test(r.cells[n][0]);
        if (taken.every(sign)) taken = [];
        // Every mark of the table is one flag field: one pattern of them
        // all ("*" and "+" are [*+]), so a row's line takes either.
        const marks = [...new Set(taken.map(({ r, c, n }) => r.cells[n][0][0]))].sort();
        const re = marks.length === 1 ? reLiteral(marks[0]) : `[${marks.map(m => (m === '#' || m === '!' ? m : '\\' + m)).join('')}]`;
        taken.forEach(({ r, c, n }) => {
            const name = c.names.includes('flag') ? `${n}_flag` : 'flag';
            const v = r.cells[n];
            r.mark = v[0][0];
            r.markRe = re;
            r.markName = name;
            r.cells[n] = [v[0].slice(1)].concat(v.slice(1));
            r.cells[name] = [r.mark];
        });
    }

    /**
     * narrowKinds narrows the captures of a header table's lines that
     * misread a row (misread(tl, r) not null) to the kinds of value their
     * columns hold (#594): a one-word column with no digit in any row of
     * the table takes a word with no digit ([^\s\d]+). So
     * "Twe2/0/32  monitoring  1  full  10G  SFP" (no name) is no row of
     * the line with a name, whose status holds no number. (A cell of
     * several words, a name or description, keeps its pattern: another
     * sample's may hold a digit.) heads, a header table's header lines:
     * also every line with an optional cell or a cell of several words,
     * which can read a row of an unseen sample a column off (#513),
     * unless it would then read one of heads. Sets the lines'
     * parts in place.
     */
    function narrowKinds(lines, rows, misread, heads = null) {
        const digit = new Map();
        const letter = new Map();
        rows.forEach(r => Object.entries(r.cells).forEach(([n, v]) => {
            if (v && v.length) digit.set(n, digit.get(n) || v.some(w => /\d/.test(w)));
            if (v && v.length) letter.set(n, letter.get(n) || v.some(w => /[A-Za-z]/.test(w)));
        }));
        lines.forEach(tl => {
            // (A line of one-word cells, none optional, reads a row's
            // words by their place: it can't read one a column off.)
            const loose = tl.split || tl.parts.some(p => p.lit === undefined && (p.opt || multiWord(p.type)));
            const own = rows.some(r => misread(tl, r) !== null);
            if (!(heads && loose) && !own) return;
            const was = tl.parts;
            tl.parts = tl.parts.map((p, k) => {
                if (p.lit !== undefined || p.type !== 'word' || digit.get(tl.cols[k]) !== false) return p;
                // (For unseen rows, a column of placeholders only, "--",
                // tells nothing of its kind.)
                if (!own && !letter.get(tl.cols[k])) return p;
                // (Only for unseen rows, the word stays untyped, with no
                // digit: the later passes still type it from its values.)
                return Object.assign({}, p, own ? { type: 're', re: '[^\\s\\d]+' } : { noDigit: true });
            });
            // (Narrowed for unseen rows only, a line that would then read
            // its table's header keeps its captures.)
            if (!own && heads.some(h => simMatch(tl, h.raw.trimEnd()) !== null)) tl.parts = was;
        });
    }

    /**
     * orderLines orders a table group's lines (widest first) so that each
     * row is read by a line that reads it as it was sliced. Of a group's
     * lines that match one sample line, TTP keeps one: the first in an
     * open record of the group, the last before the sample's first record.
     * misread(tl, r) is null when tl reads row r right or doesn't match it.
     * lines is sorted in place; returns the lines that misread a row in
     * every order tried (one of them wins it), to be set apart.
     */
    function orderLines(lines, rows, misread) {
        const apart = new Set();
        // (The rows the line TTP keeps for them misreads, apart.misread.)
        apart.misread = [];
        if (lines.length < 2 || (budget && budget.out)) return apart;
        const owner = new Map();
        lines.forEach(tl => tl.rows.forEach(r => owner.set(r, tl)));
        const seen = new Set();
        const info = rows.map(r => {
            const first = !seen.has(r.line.sample);
            seen.add(r.line.sample);
            const m = lines.filter(tl => simMatch(tl, r.line.raw) !== null);
            return { r, first, m, bad: new Set(m.filter(tl => misread(tl, r) !== null)) };
        });
        // o before b: an edge o → b.
        const after = new Map(lines.map(tl => [tl, new Set()]));
        info.forEach(({ r, first, bad }) => {
            const o = owner.get(r);
            if (!o || bad.has(o)) return;
            bad.forEach(b => (first ? after.get(b).add(o) : after.get(o).add(b)));
        });
        const ins = new Map(lines.map(tl => [tl, 0]));
        after.forEach(set => set.forEach(tl => ins.set(tl, ins.get(tl) + 1)));
        const order = [];
        const left = lines.slice();
        while (left.length) {
            // The widest line free to go next, or, in a cycle, the widest.
            let k = left.findIndex(tl => ins.get(tl) === 0);
            if (k < 0) k = 0;
            const tl = left.splice(k, 1)[0];
            order.push(tl);
            after.get(tl).forEach(x => ins.set(x, ins.get(x) - 1));
        }
        lines.splice(0, lines.length, ...order);
        const at = new Map(order.map((tl, i) => [tl, i]));
        info.forEach(({ r, first, m, bad }) => {
            if (m.length === 0) return;
            m.sort((a, b) => at.get(a) - at.get(b));
            const win = first ? m[m.length - 1] : m[0];
            // Only where a line reads the row right: one that misreads its
            // own row is no better set apart.
            const o = owner.get(r);
            if (bad.has(win) && o && !bad.has(o)) apart.add(o);
            if (bad.has(win)) apart.misread.push(r);
        });
        return apart;
    }

    /**
     * splitPair: lines a and b of a header table have one first and last
     * column and differ only in partner columns (#815), which base read
     * with one line of optional cells.
     */
    function splitPair(a, b, partnered) {
        if (!partnered.size || a.cols[0] !== b.cols[0] || a.cols[a.cols.length - 1] !== b.cols[b.cols.length - 1]) return false;
        const diff = a.cols.filter(n => !b.cols.includes(n)).concat(b.cols.filter(n => !a.cols.includes(n)));
        return diff.length > 0 && diff.every(n => partnered.has(n));
    }

    /** kindsAside is line tl with each one-word capture reading any word: value kinds never decide which column a value is under (#809, #815, #818). */
    const kindsAside = tl => ({ indent: tl.indent, parts: tl.parts.map(p => (p.lit !== undefined || multiWord(p.type) || p.glue || p.prefix || p.suffix || p.compound ? p : { name: p.name, type: 'word' })) });

    /**
     * lookalikeRows is the rows of a header table's lines that another of
     * its lines reads right but for a value under a column the row has
     * nothing under (#801): two sparse columns, "RX-PKTS" filled in some
     * rows and "TX-PKTS" in others, give two lines of one shape,
     * "{{ name }} {{ rx_pkts }} {{ state }}" and "{{ name }} {{ tx_pkts }}
     * {{ state }}", that read each other's rows, or one the other's when
     * kinds keep it from the other way ("-" in one, numbers in the
     * other). A template line can't see where a column starts (TTP reads
     * any run of spaces between its parts as one), so which line wins a
     * row is only their order, right in the samples by chance and wrong
     * for an unseen row. Such rows are left in doubt, so gate 1 fails
     * rather than pass with a value under the other column's name. Value
     * kinds don't decide it either way: a placeholder ("-", "n/a", "0")
     * takes any column's kind. Only lines with no optional part are
     * judged: a line with one is ordered against the narrower lines
     * (orderLines). Lines that the sparse partners split (#815: one
     * first and last column, other partners between) are judged
     * whatever their optional parts, and with kinds set aside a column
     * off too. headFor(r) is row r's header line; partnered, the
     * table's partner columns. Returns the rows.
     */
    function lookalikeRows(lines, headFor, partnered = new Set()) {
        const solid = lines.filter(tl => tl.parts.every(p => !p.opt));
        // (Split lines are told apart by kinds only, and kinds can't be
        // trusted, #809: "-" and "n/a" under RX-PKTS, "1500" under MTU,
        // keep "{{ rx_pkts }} {{ mtu }}" off "e1a  1500  -" in the
        // samples, not off an unseen "e3  7 1500" read as "{{ mtu }} {{
        // tx_pkts }}", mtu=7 and tx_pkts=1500.)
        const split = (a, b) => splitPair(a, b, partnered);
        const judged = lines.filter(tl => solid.includes(tl) || lines.some(o => o !== tl && split(tl, o)));
        if (judged.length < 2) return [];
        const out = new Set();
        // A split line that holds some of its lines' partner columns but
        // not all reads an unseen row that fills as many others ("e3  42
        // down" under RX-PKTS, read by the line of TX-PKTS only as
        // tx_pkts=42), and base's line of optional cells, which fills
        // them left to right, reads a TX-only row as RX: neither is safe
        // by position, so its rows are in doubt (#815 review). (Only
        // partners between the lines' first and last column count: a
        // row ending in another column is a line of its own on base too,
        // where its end tells it apart, "Gateway" last.)
        judged.forEach(tl => {
            const kin = lines.filter(o => o === tl || split(tl, o));
            if (kin.length < 2) return;
            const mid = n => partnered.has(n) && n !== tl.cols[0] && n !== tl.cols[tl.cols.length - 1];
            const all = new Set(kin.flatMap(o => o.cols.filter(mid)));
            const mine = tl.cols.filter(mid).length;
            if (mine > 0 && mine < all.size) tl.rows.forEach(r => out.add(r));
        });
        // part(m, n): column name m is n, or a part of the joined name n
        // ("mac" of "mac_name": a vague name, never a wrong one, #796).
        const part = (m, n) => m !== '' && (m === n || `_${n}_`.includes(`_${m}_`));
        // Each line's readings of another line's rows with a value under a
        // column the row has nothing under: by the pair (a, b), the rows
        // of b that a reads in place (every other value the row's own)
        // and those it reads a column off.
        // (A reading in place is also tried with each one-word capture
        // reading any word: value kinds never decide which column a value
        // is under, #809, #815. "-" under TX-PKTS and numbers under
        // RX-PKTS keep two lines from the samples' rows, not from an
        // unseen "8" under TX-PKTS. A reading a column off stays as the
        // kinds give it: #594's line with a Name reads no row without one,
        // since Status holds no number, and its rows keep their order.)
        const loose = kindsAside;
        const reads = new Map();
        judged.forEach(a => {
            const names = a.parts.map((p, k) => (p.lit === undefined ? a.cols[k] : null)).filter(n => n !== null);
            const glued = a.parts.some(p => p.glue);
            const la = loose(a);
            judged.forEach(b => {
                if (a === b) return;
                const both = solid.includes(a) && solid.includes(b);
                const apart = split(a, b);
                if (!both && !apart) return;
                const inPlace = [];
                const off = [];
                b.rows.forEach(r => {
                    const held = n => r.cells[n] && r.cells[n].length;
                    const judge = tl => {
                        const caps = simMatch(tl, r.line.raw.trimEnd());
                        if (caps === null) return null;
                        const lacking = names.map((n, k) => k).filter(k => caps[k] !== '' && !held(names[k]));
                        if (lacking.length === 0) return null;
                        if (!glued && !r.mark && lacking.every(k => fineReading(a, r, names, caps, k, headFor(r), part))) return null;
                        return names.every((n, k) => caps[k] === '' || !held(n) || r.cells[n].join(' ') === caps[k]) ? 'in' : 'off';
                    };
                    const got = judge(a);
                    let lgot = got === null || apart ? judge(la) : null;
                    // (Kinds aside, a reading of a split line counts only
                    // where each value it reads is whole cells of the row:
                    // "*" and "i" of the code cell "* i" read as col1 and
                    // network is no reading of that row, #513.)
                    if (lgot && apart && !wholeCells(la, r)) lgot = null;
                    // (Lines the partners split: any reading, kinds aside, in place or a column off.)
                    if (apart && (got || lgot)) inPlace.push(r);
                    else if (got === 'off') off.push(r);
                    else if (got === 'in' || lgot === 'in') inPlace.push(r);
                });
                reads.set(a, (reads.get(a) || new Map()).set(b, { inPlace, off }));
            });
        });
        const of = (a, b) => (reads.get(a) && reads.get(a).get(b)) || { inPlace: [], off: [] };
        judged.forEach(a => judged.forEach(b => {
            if (a === b) return;
            const { inPlace, off } = of(a, b);
            inPlace.forEach(r => out.add(r));
            // A line that reads a row a column off leaves the row in
            // doubt (#829 item 4): order can't settle it, as TTP keeps
            // the first of a group's lines that match a row in an open
            // record but the last before the sample's first record, so
            // one place or the other reads the row off its columns
            // (#594's "Po1  bundle connected" opening an unseen sample,
            // read by the line with no Name as status=bundle). A line
            // orderLines sets apart in a group of its own is no way out:
            // it is made of the samples' words and needn't match an
            // unseen row, which the other line then reads off alone
            // (" *>  198.51.100.2  0 65001 i" as metric=0, weight=65001,
            // r913a). Two lines that read each other's rows a column off
            // ("RX-PKTS  MTU  TX-PKTS", #815) were in doubt already.
            off.forEach(r => out.add(r));
        }));
        return [...out];
    }

    /**
     * wholeCells: line tl reads row r with each of its captures (and
     * literals) taking whole cells of r: no capture starts or ends inside
     * one of r's cells (lookalikeRows, #815).
     */
    function wholeCells(tl, r) {
        const caps = simMatch(tl, r.line.raw.trimEnd());
        if (caps === null) return false;
        const cuts = new Set([0]);
        let c = 0;
        r.col.names.forEach(n => {
            if (!r.cells[n] || !r.cells[n].length) return;
            c += r.cells[n].length;
            cuts.add(c);
        });
        let at = 0;
        let j = 0;
        return tl.parts.every(p => {
            const n = p.lit !== undefined ? p.lit.split(/[ \t]+/).filter(Boolean).length : caps[j] === '' ? (j++, 0) : caps[j++].split(/ +/).length;
            at += n;
            return n === 0 || cuts.has(at);
        });
    }

    /**
     * fineReading: line a reads row r's value caps[k] under names[k], a
     * column r has nothing under, and that is no other column's value
     * (lookalikeRows, #801). It is, unless
     * - the header words over the value (head, r's own header line) name
     *   that column or a part of its joined name ("MAC" under "mac_name");
     * - or r holds the value in a joined cell ("up_down_state_pfxrcd":
     *   "27w5d 3") that a's names, in order, read all of, one part each
     *   ("up_down", "state_pfxrcd").
     */
    function fineReading(a, r, names, caps, k, head, part) {
        const toks = tokensOf(expandTabs(r.line.raw));
        // The word span of each capture, and of each of r's cells.
        const capSpan = [];
        let at = 0;
        let j = 0;
        a.parts.forEach(p => {
            if (p.lit !== undefined) {
                at += p.lit.split(/[ \t]+/).filter(Boolean).length;
                return;
            }
            const v = caps[j++];
            const n = v === '' ? 0 : v.split(/ +/).length;
            capSpan.push([at, at + n]);
            at += n;
        });
        const cellSpan = new Map();
        let c = 0;
        r.col.names.forEach(n => {
            if (!r.cells[n]) return;
            cellSpan.set(n, [c, c + r.cells[n].length]);
            c += r.cells[n].length;
        });
        const [s0, s1] = capSpan[k];
        if (s1 > toks.length) return false;
        if (head) {
            const words = tokensOf(expandTabs(head.raw));
            const span = { start: toks[s0].start, end: toks[s1 - 1].end };
            const over = words.filter(w => overlap(w, span) > 0).map(w => w.text);
            if (part(cellName(over), names[k])) return true;
        }
        const x = [...cellSpan].find(([, [c0, c1]]) => c0 <= s0 && s1 <= c1);
        if (!x) return false;
        const [cell, [c0, c1]] = x;
        const inside = capSpan.map((s, i) => i).filter(i => capSpan[i][0] >= c0 && capSpan[i][1] <= c1 && capSpan[i][1] > capSpan[i][0]);
        let end = c0;
        const tiles = inside.every(i => {
            const ok = capSpan[i][0] === end && !(r.cells[names[i]] && r.cells[names[i]].length);
            end = capSpan[i][1];
            return ok;
        });
        return inside.length > 1 && tiles && end === c1 && inside.map(i => names[i]).join('_') === cell;
    }

    /**
     * eqGroup is the list group of a table of key=value rows (#519): one
     * template line per key sequence (and indent), each value captured
     * after its key, which stays literal text glued to it ("name={{ name
     * }}"), named from the key. A leading number ("0", "2:") is index and the other
     * words before the first key are flags; rows with no flags leave them
     * empty. A value with spaces is captured up to the next key=, and an
     * empty one ("private-key= ") makes its capture optional. A key with a
     * digit ("l2mtu=") is literal text on an _exact_ line where every line
     * holding it reads two or more rows (gate 1 takes it as literal text
     * repeated, #540); elsewhere it is captured as <name>_key, so gate 1
     * finds its digits inside a variable.
     */
    function eqGroup(ctx, t) {
        const rows = t.instances.flatMap(it => it.rows);
        const g = newGroup(groupName(ctx, 'entries'), true);
        const lines = eqLayout(rows);
        // Joined rows of one pair (joinOnePairs, #984) leave every other
        // row of the group on the line it reads without them, with the
        // same names, types and index/flags reading; no row's keys end
        // with the keys of a row with more words before its first key=
        // and are more (a joined line "{{ index }} speed=" would read
        // " interface=sfp1 speed=static" of another run with index
        // "interface=sfp1"), and no word before a first key= holds "="
        // (flags would take a pair); and those words are all an index or
        // all not one ("* vlan-id=up" with "1 vlan-id=10" would read "1"
        // as flags; EQ_INDEX, a cue of value kind kept fallback-only: it
        // only ever brings back 60's build; dropped, fuzz984m seed 142
        // left a silent input with more wrong values, review r985c).
        // Else the build is made again as on generate-core/60
        // (heuristicOnce, kvClash): the check is on the rows that share
        // the group, in every sample and run.
        // Rows the readings bring into the group with no row of one pair
        // (digit-free rows 60 leaves void, keyAnchored) can do the same:
        // "  XS name=up" read "  2: I vlan-id=100" as flags "2: I"
        // (fuzz984u seed 414). Where the words before a first key= are an
        // index on some rows and not on others, the build is 60's
        // (kvClash; on 60's own build this changes nothing).
        if (!kvOff && new Set(rows.filter(r => r.eq.prefix.length).map(r => EQ_INDEX.test(r.eq.prefix[0].text))).size > 1) kvClash = true;
        if (rows.some(r => r.eqOne)) {
            const kept = rows.filter(r => !r.eqOne);
            const sig = ls => new Map(ls.flatMap(l => {
                const s = JSON.stringify([l.indent, l.parts, l.exact]);
                return l.src.map(r => [r, s]);
            }));
            const now = sig(lines);
            const before = sig(eqLayout(kept));
            const kinds = new Set(rows.filter(r => r.eq.prefix.length).map(r => EQ_INDEX.test(r.eq.prefix[0].text)));
            const keys = r => r.eq.pairs.map(p => p.key);
            const ends = (b, a) => b.length > a.length && a.every((k, i) => b[b.length - a.length + i] === k);
            const sig2 = new Set(rows.map(r => JSON.stringify([r.eq.prefix.length, keys(r)])));
            const shapes = [...sig2].map(x => JSON.parse(x));
            const takes = shapes.some(([pa, ka]) => shapes.some(([pb, kb]) => pb < pa && ends(kb, ka)));
            // A joined row with words before its key, whose key ends the
            // keys of another row with more ("2 status=no" with "1
            // vlan-id=no status=up"): an unseen row that drops its words
            // ("vlan-id=10ms status=ether1") would read its first key=
            // word as the index (review r985j round 11, fuzz984u seed
            // 463), where 60 leaves it unmatched.
            const drops = rows.some(a => a.eqOne && a.eq.prefix.length && rows.some(b => ends(keys(b), keys(a))));
            // A joined line whose index is not typed an integer ("3." with
            // "4." reads re("\S*\d\S*")) takes an unseen row's first key=
            // word with a digit as its index wherever its keys sit in
            // another row's ("vlan-id=10ms status=ether1" against "2
            // status=no" and "1 vlan-id=no status=up mtu=1500"), where 60
            // leaves the row unmatched (review r985k M1, fixk).
            const loose = lines.some(l => l.src.some(r => r.eqOne) && l.parts.some(p => p.name === 'index' && p.type !== 'int' && p.type !== 'sint'));
            const eqFlag = rows.some(r => r.eq.prefix.some(t => t.text.includes('=')));
            // A joined row with words before its key= (an index too, "1
            // comment=core link") whose value capture takes several words runs to the end of the line ("eth0
            // state=up 1500" as state "up 1500"): positions can't tell
            // whether the last word is the value's, and an unseen "eth2
            // state=up 1500 extra" would read silently (review r985e S1).
            // So does one with no word before a key captured as
            // <name>_key ("port_1=up 1500"): the typed key capture anchors
            // the line, so gate 1's catch-all rule never fails it (review
            // r985f M1). (A capture of several words takes every row of
            // its line's key, so the line's type is the test.)
            const tail = lines.some(l => l.parts.some(p => p.prefix && (p.type === 'kv' || p.type === 'wide') && l.src.some(r => r.eqOne && (r.eq.prefix.length || p.keyName))));
            // A line joining one-pair rows whose rows hold different word
            // counts before the key (review r985h M1: "I XS mtu=ok" with
            // "eth0 mtu=9000"): positions can't tell an unseen row's extra
            // word from a flag, so the build is 60's, which leaves it loud.
            const spread = lines.some(l => l.src.some(r => r.eqOne) && l.parts.some(p => p.name === 'flags' && p.words && p.words[0] !== p.words[1]));
            // The same holds for one key across the build, at any indent
            // (review r985i M1): rows of " a/b=" with two words before the
            // key under a heading and with one after a blank line, or in
            // another sample, land in lines of their own, each of one
            // count, yet an unseen row with one more word fits the other;
            // so do rows at another indent ("  D D n/m=" with " eth0 n/m=":
            // "  eth2 10G n/m=no" read as flags "eth2 10G", review r985j
            // round 11, fuzz984ki seed 462).
            const across = lines.some(l => {
                if (!l.src.some(r => r.eqOne)) return false;
                const k = l.parts.filter(p => p.prefix).map(p => p.prefix).join(' ');
                if (!kvCounts.has(k)) kvCounts.set(k, new Set());
                const set = kvCounts.get(k);
                l.src.forEach(r => set.add(r.eq.prefix.length));
                return set.size > 1;
            });
            if (loose || across || spread || tail || takes || drops || eqFlag || kinds.size > 1 || kept.some(r => now.get(r) !== before.get(r))) kvClash = true;
        }
        // A join reads, or widens the type of, an unseen row 60 leaves
        // unmatched, so the input passes gate 1 where 60 is loud; a line
        // of multi-pair rows reads another unseen row's extra word before
        // its keys as a flag, as 60 does (review r985j: "XS XS lab n/m=1500"
        // as flags "XS XS lab"): loud to silent. Closing those flags would
        // turn a real extra flag right to loud, so where both are in the
        // build, in any group or sample, it is 60's (kvClash).
        if (!kvOff) {
            if (lines.some(l => !l.src.some(r => r.eqOne) && l.parts.some(p => p.name === 'flags'))) kvOpen = true;
            if (rows.some(r => r.eqOne)) kvJoin = true;
            if (kvOpen && kvJoin) kvClash = true;
        }
        lines.forEach(l => {
            const parts = l.parts.map(p => Object.assign({}, p, { name: uniqueNameOnce(g, p.name) }));
            g.lines.push(Object.assign({ indent: l.indent, parts, src: l.src }, l.exact ? { exact: true } : {}));
        });
        if (g.lines.length > 1) g.lines.forEach(markStart);
        return g;
    }

    /**
     * eqLayout is eqGroup's lines for rows, before the group takes their
     * names: [{indent, parts, src, exact}], most parts first.
     */
    function eqLayout(rows) {
        const used = new Set(['index', 'flags']);
        const names = new Map();
        const nameOf = (key, want) => {
            if (!names.has(key)) names.set(key, freeName(used, want || snake(key) || 'value'));
            return names.get(key);
        };
        const vals = new Map(); // name → [value tokens]
        const add = (n, toks) => {
            if (!vals.has(n)) vals.set(n, []);
            vals.get(n).push(toks);
        };
        const index = rows.every(r => r.eq.prefix.length === 0 || EQ_INDEX.test(r.eq.prefix[0].text));
        const shapes = new Map();
        rows.forEach(r => {
            const pre = r.eq.prefix;
            const parts = [];
            if (pre.length) {
                const lead = index ? 1 : 0;
                if (lead) {
                    parts.push({ name: 'index' });
                    add('index', [pre[0]]);
                }
                if (pre.length > lead) {
                    parts.push({ name: 'flags' });
                    add('flags', pre.slice(lead));
                }
            }
            // A key a row repeats ("tag=a tag=b") is <name>_2 the second
            // time, so both values are kept.
            const times = new Map();
            r.eq.pairs.forEach(pr => {
                const k = (times.get(pr.key) || 0) + 1;
                times.set(pr.key, k);
                const n = k === 1 ? nameOf(pr.key) : nameOf(`${pr.key}\u0001${k}`, `${nameOf(pr.key)}_${k}`);
                parts.push({ name: n, prefix: pr.key + '=' });
                if (/\d/.test(pr.key)) parts[parts.length - 1].keyName = nameOf(`\u0000${pr.key}\u0001${k}`, `${n}_key`);
                add(n, [{ text: pr.tok.text.slice(pr.key.length + 1) }].concat(pr.toks));
            });
            const key = r.indent + '|' + parts.map(p => p.prefix || p.name).join(' ');
            if (!shapes.has(key)) shapes.set(key, { indent: r.indent, parts, src: [] });
            shapes.get(key).src.push(r);
        });
        const typeOf = n => {
            const vs = vals.get(n);
            const empty = vs.some(v => v[0].text === '');
            const full = vs.filter(v => v[0].text !== '');
            // Flags with no "=" in any row hold none: they never run into
            // the key=value words after them, so a line without a row's
            // first key can't read it as flags ("RS comment=uplink" when
            // comment= is missing). (Words before the first key may hold
            // one: "mtd[readflash]:device=x".)
            if (n === 'flags') return { type: 'cell', opt: false, noEq: vs.every(v => v.every(x => !x.text.includes('='))) };
            if (full.length === 0) return { type: 'word', opt: true };
            // A value holding "=" itself ('message="Sent = 18"') runs to the
            // next key it can: words with any spaces between them.
            if (full.some(v => v.slice(1).some(x => x.text.includes('=')))) return { type: 'wide', opt: empty };
            if (full.some(v => v.length > 1)) return { type: 'kv', opt: empty };
            return { type: colType(full.map(v => tokType(v[0].text))), opt: empty };
        };
        const types = new Map([...vals.keys()].map(n => [n, typeOf(n)]));
        // A key with a digit is literal text where every line holding it
        // reads two or more rows (#519): gate 1 then finds it the same on
        // each (#540), and its field is the same in every record. Such a
        // line is _exact_, so TTP reads the key's digits as written, not as
        // any digits ("l3mtu=" is not l2mtu=), as the capture's re() did.
        // Only a key gate 1 accepts as literal text goes literal
        // (literalKeyText): "port_1=" or "ge-0/0/1=" stays captured.
        const fewest = new Map();
        shapes.forEach(sh => sh.parts.forEach(p => p.keyName && fewest.set(p.name, Math.min(fewest.has(p.name) ? fewest.get(p.name) : Infinity, sh.src.length))));
        return [...shapes.values()].sort((a, b) => b.parts.length - a.parts.length).map(sh => {
            const parts = sh.parts.map(p => Object.assign({}, p, types.get(p.name)));
            let exact = false;
            parts.forEach(p => {
                if (!p.opt) delete p.opt;
                if (!p.prefix) delete p.prefix;
                // On a line that joins one-pair rows (review r985g M1) the
                // flags take the word counts its rows hold there (one count,
                // or eqGroup falls back to 60's build), no more:
                // an unseen row with another word before the key stays
                // unmatched, as on generate-core/60, rather than folding
                // that word into flags. A line of multi-pair rows only
                // keeps its flags open, as on /60.
                if (p.name === 'flags' && sh.src.some(r => r.eqOne)) {
                    const c = sh.src.map(r => r.eq.prefix.length - (index ? 1 : 0));
                    p.words = [Math.min(...c), Math.max(...c)];
                }
                if (p.keyName && fewest.get(p.name) >= 2 && literalKeyText(p.prefix.slice(0, -1))) {
                    delete p.keyName;
                    exact = true;
                }
            });
            return { indent: sh.indent, parts, src: sh.src, exact };
        });
    }

    // literalKeyText: gate 1 accepts the key's digits as literal text
    // (parser/gate1.go literalWordFree, mirrored here and pinned by
    // generate-keyvalue-519.test.js): every word of the key (a run of
    // letters, digits, "." and "-") that holds a digit has a letter and is
    // not a MAC ("fa16.3e00.0001") or 0x number. "l2mtu" and "max-l2mtu"
    // are; "port_1" ("1"), "slot/1" and "ge-0/0/1" ("0", "1") are not.
    function literalKeyText(key) {
        return key.split(/[^A-Za-z0-9.\-]+/).every(w => !/\d/.test(w) ||
            (/[A-Za-z]/.test(w) && !/^[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}$|^0[xX][0-9A-Fa-f]+$/.test(w)));
    }

    // Words that connect the values of a header-less row (#519): kept as
    // literal text when every row has them in one place ("? (192.0.2.6) at
    // 02:01:… [ether] on vlan1").
    // A connecting word with a best-path or selection mark glued before
    // it ("*via", "*>via", #597.5).
    const CONNECTORS = new Set(['at', 'on', 'via', 'to', 'from', 'is', 'are', 'dev', 'src', 'dst', 'metric', 'proto', 'scope', 'in', 'of', 'for', 'with', 'by', 'and', 'or']);
    const markedConnector = v => /^[*>+]{1,2}[a-z]+$/.test(v) && CONNECTORS.has(v.replace(/^[*>+]+/, ''));

    /**
     * literalCell: a header-less column's constant text that is no value:
     * a connecting word, punctuation other than "-" and "*" (which stand
     * for a value: none, or a timeout), or a word in brackets ("[ether]").
     */
    function literalCell(v) {
        if (/\d/.test(v) || UNSAFE.test(v)) return false;
        return CONNECTORS.has(v.toLowerCase()) || markedConnector(v) || /^[^A-Za-z0-9*-]+$/.test(v) || /^[[(<][A-Za-z_-]+[\])>]$/.test(v);
    }

    // An interface name: letters, then numbers with "/", "." or ":"
    // between them (Gi1/0/1, eth0, vlan3, Port-channel10).
    const INTERFACE = /^[A-Za-z]{2}[A-Za-z-]*\d+(?:[/.:]\d+)*$/;
    // One to name a column by (#519): a number after a hyphen is a slot
    // path ("ge-0/0/2.0"), so "ospf-10" and "Crc-0" name no interface.
    const ifName = v => INTERFACE.test(v) && (!/-\d/.test(v) || v.includes('/'));

    /**
     * typeName names a header-less column by its values' type (#519):
     * ip, prefix, mac or interface (an address in brackets or with a comma
     * after it too), or '' when they have none.
     */
    function typeName(vals) {
        const bare = vals.map(v => v.replace(/^[([<]+|[)\]>,;]+$/g, ''));
        const t = colType(bare.map(tokType));
        if (t === 'ip' || t === 'prefix' || t === 'mac') return t;
        // IPv6 addresses and prefixes (with IPv4 ones too).
        if (bare.every(v => IPV4.test(v) || isIPv6(v))) return 'ip';
        if (bare.every(v => PREFIX4.test(v) || (/\/\d{1,3}$/.test(v) && isIPv6(v.replace(/\/\d+$/, ''))))) return 'prefix';
        if (bare.every(ifName)) return 'interface';
        // A duration ("5d18h", "3w4d", or "00:05:45" under a day): an age.
        if (bare.every(v => DURATION.test(v) || CLOCK.test(v)) && bare.some(v => DURATION.test(v))) return 'age';
        return '';
    }

    // An IPv6 address: hex groups of up to four, with "::" or eight groups.
    const isIPv6 = v => /^[0-9A-Fa-f:]+$/.test(v) && v.split(':').every(x => x.length <= 4) &&
        (/::/.test(v) ? !/:::/.test(v) && (v.match(/::/g) || []).length === 1 : v.split(':').length === 8);
    // A compact duration: numbers each with a unit letter ("5d18h", "20s").
    const DURATION = /^(?:\d+[ywdhms])+$/;

    function uniqueNameOnce(g, n) {
        g.names = g.names || new Set();
        g.names.add(n);
        return n;
    }

    // ------------------------------------------- padded label/value records

    /**
     * recordsOf splits one occurrence's padded label/value lines (#509)
     * into records [{key, lines, item, summarySplit}]: a record starts at
     * the first label/value line, and again at each line with that line's
     * label (records with or without a blank or separator line between
     * them). A table or section closes the open record; the next
     * label/value line starts a record of its own type. After a separator
     * line, a label the open record already has starts the next record of
     * its type, one missing its first label (missing; sep is the separator
     * line before a record, when there is one). A block led by a
     * label in typeStarts, or by a label that occurs more than once when
     * the open record's first label occurs only once (a summary block
     * before the records: summarySplit), starts a record type of its own.
     * item is the index of the block the record starts in.
     */
    function recordsOf(items, typeStarts) {
        const count = new Map();
        items.forEach(it => it.kind === 'kvblock' && it.lines.forEach(L => count.set(pkvKey(L), (count.get(pkvKey(L)) || 0) + 1)));
        const out = [];
        let rec = null;
        let afterSep = null;
        items.forEach((it, idx) => {
            if (it.kind === 'table' || it.kind === 'section') rec = null;
            if (it.kind === 'sep') afterSep = it.line;
            if (it.kind !== 'kvblock') return;
            const sepBefore = afterSep;
            afterSep = null;
            it.lines.forEach((L, n) => {
                const k = pkvKey(L);
                const head = n === 0 && rec && k !== rec.key && !rec.keys.has(k);
                const summarySplit = head && count.get(rec.key) === 1 && count.get(k) > 1;
                // After a separator line, a label the open record has
                // already had starts the next record of its type: the
                // record lacks its first label, and isn't more of the one
                // before (#509).
                const missingFirst = n === 0 && sepBefore && rec && k !== rec.key && rec.keys.has(k);
                if (missingFirst) {
                    rec = { key: rec.key, lines: [], keys: new Set(), item: idx, summarySplit: false, sep: sepBefore, missing: true };
                    out.push(rec);
                } else if (!rec || k === rec.key || summarySplit || (head && typeStarts.has(k))) {
                    rec = { key: k, lines: [], keys: new Set(), item: idx, summarySplit, sep: n === 0 ? sepBefore : null };
                    out.push(rec);
                }
                rec.lines.push(L);
                rec.keys.add(k);
            });
        });
        return out;
    }

    /** pkvKey is what makes two padded label/value lines the same label: its indent and label. */
    const pkvKey = L => `${L.indent}|${L.pkv.label}`;

    // A value of one or more words separated by spaces (a run of
    // per-channel values), and the same or nothing (an empty value). The
    // line's label words anchor it under gate 1's catch-all rule.
    const TEXT_RE = '\\S+(?: +\\S+)*';
    const OPT_TEXT_RE = `(?:${TEXT_RE})?`;
    // A list of numbered items ("Parent: (1)none  Tunnel: (1)AES") or a
    // plain value, as a pattern: words one space apart, then only items
    // "Name: (1)x" after a gap, so never "AES256   Hashing : SHA1" (review
    // 2 of #602). (No "|": TTP splits a chain there.)
    const ITEMS_OR_WORDS_RE = '\\S+(?: \\S+)*(?: {2,}[A-Za-z][^\\s:]*: \\(\\d+\\)\\S*)*';
    // Words none of which ends in ":" (nor is one): a value that holds no
    // label "Word :" or "Word:" (review 2 of #602).
    const NO_LABEL_RE = '\\S*[^\\s:](?: +\\S*[^\\s:])*';
    // A number and its unit, then ", " or "," before the next or the end:
    // "1075 packets,196224 bytes", "0 d, 0 h, 11 m, 54 s".
    const UNIT_PART = /(-?\d+(?:\.\d+)?) ([A-Za-z][A-Za-z/]*)(, ?|$)/y;

    /** unitParts splits a value into [{num, unit, sep}], or null when it isn't numbers with units only. */
    function unitParts(v) {
        const out = [];
        UNIT_PART.lastIndex = 0;
        let m;
        while (UNIT_PART.lastIndex < v.length && (m = UNIT_PART.exec(v))) {
            out.push({ num: m[1], unit: m[2], sep: m[3] });
            if (m[3] === '') break;
        }
        return out.length && UNIT_PART.lastIndex === v.length && out[out.length - 1].sep === '' ? out : null;
    }

    /** isDuration: the unitParts of a value are two or more numbers with time units ("0 d, 0 h, 11 m, 54 s", #514). */
    function isDuration(parts) {
        return !!parts && parts.length >= 2 && parts.every(x => /^\d+$/.test(x.num) && TIME_UNIT.test(x.unit));
    }



    const isNumber = t => ['int', 'sint', 'float'].includes(tokType(t));

    /**
     * valueSpec is how a label's values are captured, from every one of
     * them (each a {value, raw} of pkvOf, raw being the text after the
     * colon):
     * - 'text': one field, whole (empty allowed when one is empty);
     * - 'one': a single word in each: its type;
     * - 'units': two or more numbers with units, the same units in each
     *   ("1075 packets,196224 bytes"): a typed field per number;
     * - 'split': the same words in each but for plain numbers, seen twice
     *   or more ("46 Degree Celsius") or with only punctuation between
     *   them ("38 : 330351 : 442", "4.34 / 4.39"): a typed field per
     *   number, the other words literal;
     * - 'pair': a single word, then (after two or more spaces) a second
     *   label and its value, the same second label in each ("STALE" in
     *   "707b-e8e9-d329      State : STALE"): a field for each.
     * Anything else is 'text': a run of per-channel values, a list, a
     * description with words and numbers (#509).
     */
    function valueSpec(occ, pairs = true) {
        const vals = occ.map(o => o.value);
        if (vals.some(v => v === '')) return { kind: 'text', opt: true };
        if (vals.every(v => !/\s/.test(v))) return { kind: 'one', type: colType(vals.map(tokType)) };
        // A duration ("0 d, 0 h, 11 m, 54 s") is one value (#514), not a
        // field per unit.
        const parts = vals.map(unitParts);
        if (parts.every(isDuration)) return { kind: 'text', opt: false };
        const skeleton = p => p && p.map(x => `${x.unit}${x.sep}`).join('|');
        if (parts[0] && parts[0].length > 1 && parts.every(p => skeleton(p) === skeleton(parts[0]))) {
            return {
                kind: 'units',
                items: parts[0].map((x, k) => ({ unit: x.unit, sep: x.sep, type: colType(parts.map(p => tokType(p[k].num))) })),
            };
        }
        const pair = pairs && pairSpec(occ);
        if (pair) return pair;
        const toks = vals.map(v => v.split(/\s+/));
        const n = toks[0].length;
        if (toks.every(t => t.length === n)) {
            const cols = toks[0].map((_, k) => toks.map(t => t[k]));
            const lit = cols.map(c => c.every(x => x === c[0]) && !/\d/.test(c[0]) && !UNSAFE.test(c[0]));
            // Seen once, only numbers between punctuation ("4.34 / 4.39")
            // are clearly separate values.
            const sure = vals.length > 1 || cols.every((c, k) => !lit[k] || /^[^\w\s]+$/.test(c[0]));
            if (sure && lit.some(Boolean) && lit.some(x => !x) && cols.every((c, k) => lit[k] || c.every(isNumber))) {
                return { kind: 'split', items: cols.map((c, k) => (lit[k] ? { lit: c[0] } : { type: colType(c.map(tokType)) })) };
            }
        }
        // A value holding the next "label : value" pair after a gap ("0
        // Total FlowIpv4 Rem Act Rts  : 0") is never the rest of the line
        // (review 2 of #518): a phrase, which stops at the gap.
        // A list of numbered items is one value (review 1 of #602), read
        // in the list's own shape: as rest-of-line text it took the next
        // pair on a line of a plain value ("AES256   Hashing : SHA1",
        // review 2). A plain value ("RC4 AES128") is words one space apart.
        if (occ.some(o => LABEL_AFTER_GAP.test(o.value) && !ITEM_LIST.test(o.value))) return { kind: 'text', opt: false, phrase: true };
        if (occ.some(o => ITEM_LIST.test(o.value))) return { kind: 'text', opt: false, items: true };
        // A value that ends in a label ("x Uplink :") reads no word ending
        // in ":" (review 2 of #602): such a line stays unmatched.
        if (occ.some(o => LABEL_END.test(o.value))) return { kind: 'text', opt: false, noLabel: true };
        return { kind: 'text', opt: false };
    }

    // A second label and value after a value: "<value>  <label> : <value>".
    const PAIR = /^[ \t]*(\S+)[ \t]{2,}([A-Za-z][^:\s]*(?: [^:\s]+)*?)( *):( ?)[ \t]*(.*)$/;

    /** pairSpec reads a value holding a second label/value ('pair' of valueSpec), or null. */
    function pairSpec(occ) {
        const ms = occ.map(o => o.raw.match(PAIR));
        if (ms.some(m => !m)) return null;
        const form = m => `${m[2]}|${m[3] ? ' ' : ''}|${m[4] ? ' ' : ''}`;
        if (ms.some(m => form(m) !== form(ms[0]))) return null;
        const words = ms[0][2].split(' ');
        if (words.some(w => /\d/.test(w)) || !words.some(isAnchor) || UNSAFE.test(ms[0][2])) return null;
        const first = valueSpec(ms.map(m => ({ value: m[1], raw: m[1] })), false);
        if (first.kind !== 'one') return null;
        const second = valueSpec(ms.map(m => ({ value: m[5].trim(), raw: m[4] + m[5] })), false);
        if (second.kind === 'split') return null;
        return { kind: 'pair', first, label: ms[0][2], padded: !!ms[0][3], glued: !ms[0][4], second };
    }

    /** specNames is the field names a value spec captures, made unique in g. */
    function specNames(g, base, spec) {
        switch (spec.kind) {
        case 'units':
            return spec.items.map(x => uniqueName(g, `${base}_${snake(x.unit)}`));
        case 'split': {
            // A number after words is named from them ("Total Cumulative :
            // 331391"); the others from the label.
            let words = [];
            return spec.items.filter(x => {
                if (x.lit !== undefined) {
                    if (/[A-Za-z]/.test(x.lit)) words.push(x.lit);
                    return false;
                }
                return true;
            }).map((x, k) => {
                const w = k > 0 ? snake(words.slice(-SEGMENT_WORDS).join(' ')) : '';
                words = [];
                return uniqueName(g, w || base);
            });
        }
        case 'pair':
            return specNames(g, base, spec.first).concat(specNames(g, snake(spec.label) || base, spec.second));
        default:
            return [uniqueName(g, base)];
        }
    }

    /**
     * specParts is the template parts of a value: names from specNames,
     * prefix the text glued before the value (":" when the colon is glued
     * to it), or undefined.
     */
    function specParts(spec, names, prefix) {
        const out = [];
        // Glue the prefix to the first part: a variable takes it, a literal
        // starts with it.
        const add = p => {
            if (prefix !== undefined) {
                if (p.lit !== undefined) p = { lit: prefix + p.lit };
                else p.prefix = prefix;
                prefix = undefined;
            }
            out.push(p);
        };
        if (spec.kind === 'text' && spec.phrase) {
            add({ name: names[0], type: 'phrase' });
        } else if (spec.kind === 'cell') {
            // A value before another pair's label (#601): words one space
            // apart, maybe none.
            add(spec.opt ? { name: names[0], type: 'cell', opt: true } : { name: names[0], type: 'cell' });
        } else if (spec.kind === 'text' && spec.items) {
            add({ name: names[0], type: 're', re: ITEMS_OR_WORDS_RE });
        } else if (spec.kind === 'text' && spec.noLabel) {
            add({ name: names[0], type: 're', re: NO_LABEL_RE });
        } else if (spec.kind === 'text') {
            add({ name: names[0], type: 're', re: spec.opt ? OPT_TEXT_RE : TEXT_RE, rest: true, opt: spec.opt });
        } else if (spec.kind === 'one') {
            add({ name: names[0], type: spec.type });
        } else if (spec.kind === 'units') {
            spec.items.forEach((x, n) => {
                add({ name: names[n], type: x.type });
                if (x.sep === ',') prefix = `${x.unit},`;
                else out.push({ lit: x.unit + x.sep.trim() });
            });
        } else if (spec.kind === 'split') {
            let n = 0;
            spec.items.forEach(x => add(x.lit !== undefined ? { lit: x.lit } : { name: names[n++], type: x.type }));
        } else {
            const nFirst = 1; // the first value is a single word
            out.push(...specParts(spec.first, names.slice(0, nFirst), prefix));
            prefix = undefined;
            const words = spec.label.split(' ');
            let colon = ':';
            if (!spec.padded) colon = words.pop() + ':';
            words.forEach(w => out.push({ lit: w }));
            if (spec.glued) out.push(...specParts(spec.second, names.slice(nFirst), colon));
            else {
                out.push({ lit: colon });
                out.push(...specParts(spec.second, names.slice(nFirst)));
            }
        }
        return out;
    }

    /**
     * reLiteral is a regex matching word literally (a label word with a
     * digit). '"' would end re("…")'s argument and "|" would split the
     * variable's functions, so both are written as \x escapes.
     */
    const reLiteral = w => w.replace(/[.*+?^${}()[\]<>\\]/g, '\\$&').replace(/"/g, '\\x22').replace(/\|/g, '\\x7c');

    /**
     * recordLines is the template lines of a padded label/value record
     * type (#509): one line per label (and per colon form, glued to the
     * value or followed by a space), in the order the labels come in, each
     * named from its label; an indented label (a sub-label) is named with
     * the label above it ("Total US Data" / "US v6Data" →
     * total_us_data_us_v6data). A label word with a digit ("802.1P",
     * "v6Data") is literal text when its template line labels two or more
     * sample lines and no other label of the record type differs from it in
     * its digits alone (#540): gate 1 counts its digits as covered then. A
     * word on one line only, or one that varies ("ONT IP 0" / "ONT IP 1",
     * which TTP's literal, its digit runs \d+, wouldn't tell apart), is
     * captured as the label's own text (<field>_label).
     */
    function recordLines(g, rt) {
        // The labels in order, as a linked list (key → the next key): a new
        // label goes right after the one before it in its record, or first.
        // A list's indexOf and splice per line were quadratic in the labels.
        const after = new Map();
        let first;
        const occ = new Map(); // key → [line]
        const parentOf = new Map();
        // A line of another group or record between a sub-label and the
        // label above it in its record (#597.2: hp_procurve's "IP Mgmt -
        // Pkts Rx" line, in a group of its own, between "CPU Util (%)" and
        // the "Pkts Tx" under it): that label is no parent of it, and
        // names nothing of it (pkts_tx, never cpu_util_pkts_tx). Blank
        // lines between don't count.
        const foreignBetween = (P, L, rec) => {
            const ls = sampleLines.get(L);
            if (!ls || sampleLines.get(P) !== ls || P.index >= L.index) return false;
            const inRec = rec.inRec || (rec.inRec = new Set(rec.lines));
            for (let k = P.index + 1; k < L.index; k++) if (ls[k].kind !== 'blank' && !inRec.has(ls[k])) return true;
            return false;
        };
        rt.records.forEach(rec => {
            let prev;
            // The lines before L with less indent than every line after
            // them up to L: the last one with less indent than L is its
            // parent (a backward scan per line was quadratic).
            const outer = [];
            rec.lines.forEach(L => {
                const k = pkvKey(L);
                while (outer.length && outer[outer.length - 1].indent.length >= L.indent.length) outer.pop();
                const parent = outer[outer.length - 1];
                outer.push(L);
                if (!occ.has(k)) {
                    occ.set(k, []);
                    if (prev === undefined) {
                        after.set(k, first);
                        first = k;
                    } else {
                        after.set(k, after.get(prev));
                        after.set(prev, k);
                    }
                    if (parent && !foreignBetween(parent, L, rec)) parentOf.set(k, parent.pkv.label);
                }
                prev = k;
                occ.get(k).push(L);
                // A later pair's line (review 1 of #602).
                (L.pkv.more || []).forEach(p => (p.k = k));
            });
        });
        const keys = [];
        for (let k = first; k !== undefined; k = after.get(k)) keys.push(k);
        // Labels by their digit-masked form: two in one form differ in
        // their digits alone.
        const digitForm = k => k.replace(/\d+/g, '0');
        const masked = new Map();
        keys.forEach(k => masked.set(digitForm(k), (masked.get(digitForm(k)) || 0) + 1));
        const out = [];
        // A label that comes after another pair on some line (#601) has
        // one spec and one field however it comes: its values are those
        // of every line (first on its own line or after another value).
        // An item of a list value (morePairs) is named under its line's
        // label: "Encryption" / "Tunnel" → encryption_tunnel.
        // That holds for a label leading a line with no parent, after
        // another pair on a line with no parent. Otherwise a later label is
        // a field per line it comes on ("State" after "Primary server"
        // and after "Secondary server": primary_server_state,
        // secondary_server_state; "Bytes Rx" on a session's line and on
        // its tunnels' lines), never one list of all (review 1 of #602).
        const leadLabels = new Set(keys.filter(k => !parentOf.has(k)).map(k => occ.get(k)[0].pkv.label));
        // Labels that lead a line and follow another pair in one record
        // are two fields there ("State : up" over "Server : …  State :
        // reachable"): one field is shared only when the two forms never
        // meet in a record, a wrapped line (review 2 of #602).
        const together = new Set();
        rt.records.forEach(rec => {
            const leads = new Set(rec.lines.filter(L => !parentOf.has(pkvKey(L))).map(L => L.pkv.label));
            rec.lines.forEach(L => (L.pkv.more || []).forEach(p => {
                if (!p.of && leads.has(p.label)) together.add(p.label);
            }));
        });
        const sharedPair = p => !p.of && leadLabels.has(p.label) && !together.has(p.label) && !parentOf.has(p.k);
        const pairKey = p => (p.of ? `${p.of} ${p.label}` : sharedPair(p) ? p.label : `${p.k}\u0000${p.label}`);
        const ctxOf = p => `${parentOf.get(p.k) || ''}\u0000${p.label}`;
        const leadsOf = new Map(); // a later label in its parent → its lead labels
        const laterOcc = new Map(); // label → [{value, raw}]
        rt.records.forEach(rec => rec.lines.forEach(L => (L.pkv.more || []).forEach(p => {
            if (!laterOcc.has(pairKey(p))) laterOcc.set(pairKey(p), []);
            laterOcc.get(pairKey(p)).push(p);
            if (!p.of && !sharedPair(p)) leadsOf.set(ctxOf(p), (leadsOf.get(ctxOf(p)) || new Set()).add(p.lead));
        })));
        // A later label's field is named from it, after its line's parent
        // and, when it comes after several lead labels, after its lead.
        const pairName = p => snake(p.of ? `${p.of} ${p.label}` : sharedPair(p) ? p.label : [parentOf.get(p.k), leadsOf.get(ctxOf(p)).size > 1 ? p.lead : '', p.label].filter(Boolean).join(' ')) || 'value';
        const firstOcc = new Map(); // label → [pkv] of lines it leads, no parent
        keys.forEach(k => {
            if (parentOf.has(k) || !laterOcc.has(occ.get(k)[0].pkv.label)) return;
            const label = occ.get(k)[0].pkv.label;
            firstOcc.set(label, (firstOcc.get(label) || []).concat(occ.get(k).map(L => L.pkv)));
        });
        const shared = new Map(); // label → {spec, names, occ}
        const sharedOf = (label, base) => {
            if (!shared.has(label)) {
                const os = (firstOcc.get(label) || []).concat(laterOcc.get(label));
                const spec = valueSpec(os);
                shared.set(label, { spec, names: specNames(g, base, spec), occ: os });
            }
            return shared.get(label);
        };
        // A value with another pair after it ends at the gap before that
        // pair's label: its words one space apart (a cell), unless one of
        // its values has a gap of its own.
        const beforeGap = (spec, os) => (spec.kind === 'text' && !spec.phrase && !os.some(o => / {2}/.test(o.value)) ? { kind: 'cell', opt: spec.opt } : spec);
        // A form is what a line's template text depends on: its value glued
        // to the colon or not, its label glued to the colon, and the pairs
        // after its first one.
        const formOf = L => `${L.pkv.glued ? 1 : 0}${L.pkv.labelGlued ? 1 : 0}${L.pkv.items ? 1 : 0}|${(L.pkv.more || []).map(p => `${p.label}${p.padded ? ' ' : ''}`).join('|')}`;
        const mine = [];
        keys.forEach(k => {
            const ls = occ.get(k);
            const label = ls[0].pkv.label;
            const base = snake((parentOf.has(k) ? parentOf.get(k) + ' ' : '') + label) || 'value';
            const words = label.split(' ');
            const varies = masked.get(digitForm(k)) > 1;
            const sh = !parentOf.has(k) && laterOcc.has(label) ? sharedOf(label, base) : null;
            // A line whose value is a list of items has no value of its own.
            const plain = ls.filter(L => !L.pkv.items).map(L => L.pkv);
            const spec = sh ? sh.spec : valueSpec(plain);
            const own = sh ? sh.occ : plain;
            // A form's parts: each digit-bearing label word a capture of
            // its own text, or (lit) literal when it has a letter; "1/0" or
            // "Layer 2"'s "2" is a value gate 1 wants captured.
            const formParts = (src, lit, labelNames, names) => {
                const { glued, labelGlued } = src[0].pkv;
                const more = src[0].pkv.more || [];
                const parts = words.map((w, i) => (/\d/.test(w) && !(lit && litWord(w)) ? { name: labelNames[i], type: 're', re: reLiteral(w) } : { lit: w }));
                // A glued label's colon follows its last word, literal or
                // captured ("Assigned {{ …_label }}:", review 1 of #602).
                const last = parts[parts.length - 1];
                if (labelGlued && !glued) {
                    if (last.lit !== undefined) last.lit += ':';
                    else last.suffix = ':';
                }
                else if (!glued) parts.push({ lit: ':' });
                // A value before another pair that ends in the same "," or
                // ";" on every line ("Mdi : AUTO,  Clock : -") has it as
                // literal text glued after it (review 1 of #602).
                const sep = (vals, ps) => {
                    const v = ps[ps.length - 1];
                    const end = vals.length && vals.every(x => x.length > 1 && /[,;]$/.test(x) && x.slice(-1) === vals[0].slice(-1)) ? vals[0].slice(-1) : '';
                    if (end && v && v.lit === undefined && !v.suffix) v.suffix = end;
                    return ps;
                };
                if (!src[0].pkv.items) parts.push(...(more.length ? sep(src.map(L => L.pkv.value), specParts(beforeGap(spec, own), names, glued ? ':' : undefined)) : specParts(spec, names, glued ? ':' : undefined)));
                more.forEach((p, n) => {
                    const ps = sharedOf(pairKey(p), pairName(p));
                    const ws = p.label.split(' ');
                    ws.forEach(w => parts.push({ lit: w }));
                    if (p.padded) parts.push({ lit: ':' });
                    else parts[parts.length - 1].lit += ':';
                    parts.push(...(n + 1 < more.length ? sep(src.map(L => L.pkv.more[n].value), specParts(beforeGap(ps.spec, ps.occ), ps.names)) : specParts(ps.spec, ps.names)));
                });
                return parts;
            };
            const forms = new Map();
            ls.forEach(L => {
                const f = formOf(L);
                if (!forms.has(f)) forms.set(f, []);
                forms.get(f).push(L);
            });
            // A form is literal when it labels two or more lines and the
            // literal line keeps an anchor word or a typed capture: a lone
            // "Encryption-3DES-AES" before a text value would be a
            // catch-all line.
            const sides = [...forms.values()];
            const literal = sides.map(src => !varies && src.length >= 2 && !catchAllParts(formParts(src, true, [], [])));
            // Names first, shared by every form; a label field only when a
            // form captures the word.
            const labelNames = words.map(w => (/\d/.test(w) && sides.some((src, f) => !(literal[f] && litWord(w))) ? uniqueName(g, `${base}_label`) : null));
            const names = sh ? sh.names : plain.length ? specNames(g, base, spec) : [];
            sides.forEach((src, f) => {
                const tl = { indent: ls[0].indent, parts: formParts(src, literal[f], labelNames, names), src, from: rt, key: k };
                out.push(tl);
                mine.push(tl);
            });
        });
        // A rest-of-line value that would read another form's line (one
        // with more pairs after it, #601) is words one space apart instead.
        if (!(budget && budget.out) && laterOcc.size) {
            mine.forEach(tl => {
                const v = tl.parts[tl.parts.length - 1];
                if (!v.rest || v.type !== 're') return;
                if (!mine.some(o => o !== tl && o.key === tl.key && o.src.some(L => simMatch(tl, L.raw)))) return;
                const was = Object.assign({}, v);
                delete v.rest;
                delete v.re;
                v.type = 'cell';
                if (!tl.src.every(L => simMatch(tl, L.raw))) {
                    Object.keys(v).forEach(x => delete v[x]);
                    Object.assign(v, was);
                }
            });
        }
        return out;
    }

    /** pluralName is a group name's plural: "mac_address" → "mac_addresses", "interface" → "interfaces". */
    function pluralName(n) {
        return /(?:ss|sh|ch|x)$/.test(n) ? n + 'es' : plural(n);
    }

    /**
     * recordGroup builds a padded label/value record type (#509): a list
     * group named from its first label (mac_addresses*) when a sample or
     * section has two or more such records, with _start_ on that label;
     * else one group ("info"), or, inside a section, the section's own
     * lines.
     */
    function recordGroup(ctx, rt, parent) {
        const per = new Map();
        rt.records.forEach(r => per.set(r.at, (per.get(r.at) || 0) + 1));
        const list = [...per.values()].some(n => n > 1);
        if (parent && !list) {
            parent.lines.push(...recordLines(parent, rt));
            return null;
        }
        const label = rt.records[0].lines[0].pkv.label;
        const g = newGroup(groupName(ctx, list ? pluralName(snake(label) || 'record') : 'info'), list);
        g.lines = recordLines(g, rt);
        // Each record starts at its type's first label (more than one when
        // record types were merged), not at the first line of a record that
        // lacks it.
        const starts = new Set(rt.records.map(r => r.start));
        if (g.lines.length > 1) g.lines.filter(tl => starts.has(tl.key)).forEach(markStart);
        const sep = list && sepStart(ctx, rt);
        if (sep) g.lines.unshift(sep);
        return g;
    }

    /**
     * placeExcludes adds exclude("<word>") to a data line that would also
     * match a line the void group ignores (the fake header record), on the
     * first variable that captures a plain word there, unless that would
     * drop a line of its own that no other line reads.
     */
    function placeExcludes(ctx, groups, lines) {
        const entries = dataEntries(groups);
        // The values data lines read where the void group ignores nothing
        // (#592 review): a word in one of them is data somewhere.
        let values = null;
        const isValue = w => (values = values || dataValues(ctx, groups, lines)).some(v => v.includes(w));
        // A line the void group ignores, by its text: that text is ignored
        // wherever it is.
        const voidKey = L => L.indent + L.tokens.map(t => t.text).join(' ');
        const voids = new Set(ctx.voidLines.map(voidKey));
        const walk = gs => gs.forEach(g => {
            g.lines.forEach(tl => {
                // tl's own data lines with what it reads there. An exclude()
                // of a word tl reads on one that no other line reads would
                // drop that line's values (#530): a line typed from
                // "Unconfigured" must not exclude it.
                let own = null;
                const ownLines = () => (own = own || (tl.src || []).filter(L => !voids.has(voidKey(L))).map(L => ({ L, caps: simMatch(tl, L.raw) })).filter(o => o.caps));
                const readElsewhere = L => entries.some(e => e.tl !== tl && simKeep(e.tl, L.raw));
                const drops = (i, h) => ownLines().some(o => (h.sub ? (o.caps[i] || '').includes(h.w) : o.caps[i] === h.w) && !readElsewhere(o.L));
                ctx.voidLines.forEach(L => {
                    const caps = simMatch(tl, L.raw);
                    if (!caps) return;
                    const m = [L.raw].concat(caps);
                    const vars = tl.parts.filter(p => p.lit === undefined);
                    // One exclude per header: skip a header an exclude already drops.
                    if (vars.some((p, i) => excludes(p, m[i + 1]))) return;
                    // The first capture with no exclude() yet, else the
                    // first with one: its exclude()s are chained (#590),
                    // two at most. Not for a line with a digit: it holds a
                    // value the void group was given, no header, so only a
                    // capture's first exclude() drops it, as before, and
                    // anchorLines may give it back to the data line.
                    // Chained only on a word that is no value (#592
                    // review): the engine's exclude() drops any value
                    // holding the word, so "State is {{ state }}" chaining
                    // "MASTER" and "BACKUP" drops the states of every
                    // other sample.
                    // (Under allowlist v6, a capture TTP's exclude() would
                    // drop a value holding the word in takes notequal() of
                    // its whole header value instead, #889: headerWord.)
                    // Only a table's header line of two or more cells
                    // (headerCells), never a statement the heuristic read
                    // as one, and only a whole cell of it.
                    const ne = allowNotequal && ctx.voidWhy && ctx.voidWhy.get(L) === 'header' ? headerCells(L).map(c => c.text) : null;
                    if (ne && ne.length < 2) ne.length = 0;
                    for (const chain of /\d/.test(L.raw) ? [false] : [false, true]) {
                        const i = vars.findIndex((p, i) => {
                            const v = m[i + 1];
                            // Not on a capture with text glued to it ("[{{ name }}]",
                            // #516): the word would be its brackets' inside, as
                            // the capture of "[onboard]" was not before.
                            if (!(v && (guards(p) > 0) === chain && guards(p) < MAX_CHAIN && !p.prefix && !p.suffix && /^[A-Za-z][A-Za-z0-9 _/-]*$/.test(v))) return false;
                            const h = headerWord(p, v, ne);
                            return h && !drops(i, h) && !valueLike(tl, p, h.w, chain ? isValue : () => false);
                        });
                        if (i >= 0) {
                            addHeaderWord(vars[i], headerWord(vars[i], m[i + 1], ne));
                            break;
                        }
                    }
                });
            });
            walk(g.children);
        });
        walk(groups);
    }

    /**
     * notequalText: v can be notequal()'s argument (#889): column()'s
     * header text form (no space at either end, no two in a row; gate 1's
     * ValidColumnHeader), of plain characters only, so it reads the same
     * in gottp and in Python TTP, and a header cell's length (headerWord).
     */
    function notequalText(v) {
        return /^[A-Za-z0-9][A-Za-z0-9_\/.:#%+-]*(?: [A-Za-z0-9_\/.:#%+-]+)*$/.test(v) && /[A-Za-z]/.test(v) &&
            v.split(' ').length <= MAX_WHOLE_WORDS && v.length <= MAX_WHOLE_LENGTH;
    }

    /**
     * dataValues is every value a data line reads on a sample line the
     * void group doesn't ignore (by its text): the words seen in a data
     * position (#592 review).
     */
    function dataValues(ctx, groups, lines) {
        const voidKey = L => L.indent + L.tokens.map(t => t.text).join(' ');
        const voids = new Set(ctx.voidLines.map(voidKey));
        const entries = dataEntries(groups);
        const index = matchIndex(entries);
        const out = new Set();
        lines.forEach(L => {
            if (L.kind === 'blank' || voids.has(voidKey(L))) return;
            index.candidates(L).forEach(e => (simMatch(e.tl, L.raw) || []).forEach(v => v && out.add(v)));
        });
        return [...out];
    }

    /**
     * valueLike: word w, read by capture p of tl on a line the void group
     * ignores, is a value there, not a header (#592 review): a data line
     * reads it (isValue), or a literal word before p labels it, so the
     * ignored line is that label's line with another value ("State is
     * {{ state }}" on "State is BACKUP").
     */
    function valueLike(tl, p, w, isValue) {
        if (isValue(w)) return true;
        const at = tl.parts.indexOf(p);
        return tl.parts.slice(0, at).some(x => !isVar(x) && x.lit.split(/[ \t]+/).some(isAnchor));
    }

    // ------------------------------------------------ construction checks

    /** dataEntries is every data template line with its group, in template order. */
    function dataEntries(groups) {
        const out = [];
        const walk = gs => gs.forEach(g => {
            g.lines.forEach(tl => out.push({ tl, g }));
            walk(g.children);
        });
        walk(groups);
        return out;
    }

    const isVar = p => p.lit === undefined;

    /**
     * anchored: tl holds a literal word that anchors it under gate 1's
     * catch-all rule: two or more letters, no digit, and not between two
     * captures.
     */
    function anchored(tl) {
        const at = tl.parts.map((p, i) => (isVar(p) ? i : -1)).filter(i => i >= 0);
        if (at.length === 0) return true;
        return tl.parts.some((p, i) => !isVar(p) && isAnchor(p.lit) && (i < at[0] || i > at[at.length - 1]));
    }

    /**
     * catchAllParts: every capture of parts is a phrase, a cell, optional
     * or a run of words (TEXT_RE), and no literal word anchors them (gate
     * 1's catch-all rule).
     */
    function litWord(w) { return w.split(/[^A-Za-z0-9.\-]+/).every(x => !/\d/.test(x) || (/[A-Za-z]/.test(x) && !/^[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}\.[0-9A-Fa-f]{4}$|^0[xX][0-9A-Fa-f]+$/.test(x))); }

    function catchAllParts(parts) {
        const vars = parts.filter(isVar);
        return vars.length > 0 && vars.every(p => multiWord(p.type) || p.opt || (p.type === 're' && (p.re === TEXT_RE || p.re === OPT_TEXT_RE))) && !anchored({ parts });
    }

    /** catchAll: every capture of tl is a phrase, a cell or optional, and no literal word anchors it (gate 1's catch-all rule). */
    function catchAll(tl) {
        const vars = tl.parts.filter(isVar);
        return vars.length > 0 && vars.every(p => multiWord(p.type) || p.opt) && !anchored(tl);
    }

    /** lineShape is what a template line matches: its indent, literals and capture types. */
    function lineShape(tl) {
        return tl.indent + '|' + tl.parts.map(p => (isVar(p) ? `${p.prefix || ''}{${p.type}${p.re || ''}${p.opt ? '?' : ''}}` : p.lit)).join(' ');
    }

    function isStart(tl) {
        return !!tl.startIndicator || tl.parts.some(p => p.start);
    }

    /**
     * exactLines rebuilds template line tl of group g from the sample lines
     * it was made from (tl.src), one line per indent and word count: a word
     * the same in two or more of them stays literal, every other word is
     * one capture of its type. A one-word line with no typed capture takes
     * the shape of its values (shapesFor: "ACT_OUT" is
     * [A-Za-z][A-Za-z_-]*), so it is typed (#521). A longer line with no
     * typed capture and no literal word to anchor it, or one with nothing
     * captured, carries no data the heuristic can match safely: its sample
     * lines go to the void group when they hold no digit. Returns the new
     * lines. dry: only says, as the result's voided, how many sample lines
     * would go to the void group (nothing is added to it, no name taken).
     * The result's keyed: how many joined rows of one key=value pair
     * (#984) would have their key= word captured as (part of) a value.
     */
    function exactLines(ctx, g, tl, dry = false) {
        const names = tl.parts.filter(isVar).map(p => p.name);
        const by = new Map();
        (tl.src || []).forEach(L => {
            const k = `${L.indent}|${L.tokens.length}`;
            if (!by.has(k)) by.set(k, []);
            by.get(k).push(L);
        });
        const out = [];
        out.voided = 0;
        out.keyed = 0;
        const toVoid = ls => {
            if (dry) out.voided += ls.length;
            else ls.forEach(L => addVoid(ctx, L, false));
        };
        // Joined rows of one key=value pair (joinOnePairs, #984) whose value
        // is the row's last word: the key stays literal text glued to the
        // value's capture, as on a key=value line ("descr=10ms" →
        // descr={{ descr }}), so the line holds the key and the value is
        // the word after it. (A key with a digit, or a value of several
        // words, is left as before.)
        const keyAt = (ls, k) => {
            const key = ls[0].eqOne && ls[0].eq && ls[0].eq.pairs.length === 1 ? ls[0].eq.pairs[0].key : null;
            return key && !/\d/.test(key) && k === ls[0].tokens.length - 1 &&
                ls.every(L => L.eqOne && L.eq.pairs.length === 1 && L.eq.pairs[0].key === key && L.eq.pairs[0].tok === L.tokens[k] && L.tokens[k].text.length > key.length + 1) ? key : null;
        };
        by.forEach(ls => {
            let v = 0;
            // (The key= word of a joined row is layout: unless keyAt keeps
            // the key literal, or the whole word is literal text, a capture
            // would take it, "descr=lab" or "Reqid=40b30053" read as a
            // value, review r985d M1: counted as keyed.)
            const keyTok = L => (L.eqOne && L.eq && L.eq.pairs.length === 1 ? L.tokens.indexOf(L.eq.pairs[0].tok) : -1);
            ls[0].tokens.forEach((t, k) => {
                const at = ls.filter(L => keyTok(L) === k);
                if (!at.length || keyAt(ls, k)) return;
                const vals = ls.map(L => L.tokens[k].text);
                if (!(ls.length > 1 && vals.every(x => x === vals[0]) && !/\d/.test(vals[0]) && !UNSAFE.test(vals[0]))) out.keyed += at.length;
            });
            const parts = ls[0].tokens.map((t, k) => {
                const key = keyAt(ls, k);
                if (key) {
                    const name = v < names.length ? names[v] : dry ? 'value' : uniqueName(g, names[0] || 'value');
                    v++;
                    return { name, prefix: key + '=', type: colType(ls.map(L => tokType(L.tokens[k].text.slice(key.length + 1)))) };
                }
                const vals = ls.map(L => L.tokens[k].text);
                // A word is fixed text only when two or more lines agree on it:
                // a word seen once may be a value.
                if (ls.length > 1 && vals.every(x => x === vals[0]) && !/\d/.test(vals[0]) && !UNSAFE.test(vals[0])) return { lit: vals[0] };
                const name = v < names.length ? names[v] : dry ? 'value' : uniqueName(g, names[0] || 'value');
                v++;
                return { name, type: colType(vals.map(tokType)) };
            });
            const line = { indent: ls[0].indent, parts, src: ls, from: tl.from };
            const typed = parts.some(p => isVar(p) && p.type !== 'word');
            if (!parts.some(isVar)) {
                toVoid(ls);
                return;
            }
            if (!typed && !parts.some(p => (!isVar(p) && isAnchor(p.lit)) || (isVar(p) && p.prefix))) {
                // One word with nothing to anchor it (a name on a line of its
                // own) takes the value shape of its words ("ACT_OUT" →
                // [A-Za-z][A-Za-z_-]*), so the line is typed. Several such
                // words, or a word with no shape, leave the lines to the void
                // group when they hold no digit.
                const shaped = parts.length === 1 && parts.every((p, k) => {
                    if (!isVar(p)) return true;
                    const vals = ls.map(L => L.tokens[k].text);
                    const sh = shapesFor(vals).find(x => x !== '[^\\s:]+' && vals.every(v => shapeRegex(x).test(v)));
                    if (!sh) return false;
                    p.type = 're';
                    p.re = sh;
                    return true;
                });
                if (!shaped) {
                    toVoid(ls);
                    return;
                }
            }
            if (isStart(tl)) markStart(line);
            out.push(line);
        });
        return out;
    }

    /**
     * guardCatchAll replaces every catch-all line (only phrases, no anchor
     * word: gate 1 fails it, and it matches any line) with exactLines
     * (#521). It needs no simulation.
     */
    function guardCatchAll(ctx, groups) {
        const walk = gs => gs.forEach(g => {
            if (g.lines.some(catchAll)) {
                // A rebuilt line the same as one the group has already
                // would match the same lines twice: it is left out.
                const seen = new Set();
                // A line of joined rows of one key=value pair (joinOnePairs,
                // #984) that exactLines would leave in part to the void group
                // stays as it is: its rows are rows, none is dropped, and gate
                // 1 fails the line by its catch-all rule ('descr=a b':
                // no reading of the words is sound). Where exactLines types
                // every row ("Reqid=40b30053  -1407954565:1812", "descr=10ms"
                // read as descr={{ descr }}), its lines are used, as for any
                // other line; nor where they would capture a row's key=
                // word, the key being layout ("descr=lab rack 7" as
                // {{ descr }} {{ descr_2 }} {{ descr_3 }}, "Reqid=40b30053
                // -1407954565:1812" as {{ reqid }} {{ reqid_2 }}: an unseen
                // "mtu=a b 5" would read as descr "mtu=a", review r985d M1).
                const joined = tl => tl.src && tl.src.length > 0 && tl.src.every(L => L.eqOne);
                const keep = tl => {
                    if (!joined(tl)) return false;
                    const x = exactLines(ctx, g, tl, true);
                    return x.voided > 0 || x.keyed > 0;
                };
                g.lines = g.lines.flatMap(tl => (catchAll(tl) && !keep(tl) ? exactLines(ctx, g, tl) : [tl])).filter(tl => {
                    const k = lineShape(tl);
                    if (seen.has(k)) return false;
                    seen.add(k);
                    return true;
                });
            }
            walk(g.children);
        });
        walk(groups);
    }

    // A re() that takes any word, or any words: a capture with one is no
    // more typed than one with no pattern (#530).
    const GENERIC_RES = [/^\\S[+*]$/, /^\\S\+\(\?: \+?\\S\+\)(?:\*|\{\d+(?:,\d+)?\})$/, /^\\S\+\(\?: \+\[\^\\s=\]\+\)\*$/, /^\[\^\\x22\]\*$/, /^\[\^\\s,;\]\+\(\?: \[\^\\s,;\]\+\)\*$/];
    const genericRe = re => {
        const m = re.match(/^\(\?:(.*)\)\?$/);
        return GENERIC_RES.some(g => g.test(m ? m[1] : re));
    };

    /** untypedPart: a capture with no type: a word (one with no digit too), words, or a re() of any words. */
    function untypedPart(p) {
        if (p.type === 're') return genericRe(p.re);
        return p.type === 'word' || multiWord(p.type);
    }

    /** weakPart: a capture typed only by a shape that takes nearly any word (WEAK_SHAPES). */
    function weakPart(p) {
        return p.type === 're' && WEAK_SHAPES.has(p.re);
    }

    /**
     * untypedLine: no capture of tl has a strong type (each is untyped or
     * weak: weakPart), and two or more are untyped unless all are; and no
     * literal text on it (glued text included) has a word of two letters in
     * a row and no digit. Such a line matches nearly any line of its word
     * count, other groups' lines too (#530): a weak shape beside two
     * untyped captures types it no more than none.
     */
    function untypedLine(tl) {
        const vars = tl.parts.filter(isVar);
        if (vars.length === 0 || !vars.every(p => untypedPart(p) || weakPart(p))) return false;
        if (!vars.every(untypedPart) && vars.filter(untypedPart).length < 2) return false;
        const text = tl.parts.map(p => (isVar(p) ? `${p.prefix || ''} ${p.suffix || ''}` : p.lit)).join(' ');
        return !text.split(/\s+/).some(isAnchor);
    }

    // Value shapes an untyped capture can take from its values (#530),
    // narrowest first: shapesFor's, less the three that take nearly any
    // word ("[^\s:]+", a word with a letter, a word with no digit), which
    // would leave the line as loose as before.
    const WEAK_SHAPES = new Set(['[^\\s:]+', '\\S*[A-Za-z]\\S*', '[^\\s\\d]+']);

    /** strongShapes is the strong shapes every word of vals fits, narrowest first. */
    function strongShapes(vals) {
        const words = vals.flatMap(v => v.split(/ +/)).filter(Boolean);
        if (words.length === 0) return [];
        return shapesFor(words).filter(x => !WEAK_SHAPES.has(x) && words.every(w => shapeRegex(x).test(w)));
    }

    // A frame word: punctuation only, as a table's "|" border.
    // A border or separator a row holds in one place, never a value: "|",
    // ":", "=" (a "-" or "*" can be a value: no size, the best route).
    const BORDER = /^(?:\|+|:|=)$/;
    const FRAME = /^[^A-Za-z0-9]+$/;

    /**
     * labelOf reads a line as "<frame> <label>: <value> <frame>": the
     * frame is punctuation-only words at either end ("|"); the label is up
     * to four words of letters (no digit, no "," or ";"), one of them an
     * anchor, the last ending in ":" (or a ":" of its own). Returns {pre, label, value, post} as
     * token lists, or null.
     */
    function labelOf(L) {
        const toks = L.tokens;
        const frame = t => FRAME.test(t.text) && !t.text.includes(':');
        let a = 0;
        while (a < toks.length && frame(toks[a])) a++;
        let b = toks.length;
        while (b > a && frame(toks[b - 1])) b--;
        for (let k = a; k < Math.min(b, a + 4); k++) {
            const w = toks[k].text;
            // A label word: letters first, no digit, no separator.
            if (!/^[A-Za-z(][A-Za-z()/_.'-]*:?$/.test(w) && w !== ':') return null;
            if (/:$/.test(w)) {
                const label = toks.slice(a, k + 1);
                if (k === a && w === ':') return null;
                if (!label.some(t => isAnchor(t.text.replace(/:$/, ''))) || k + 1 >= b) return null;
                return { pre: toks.slice(0, a), label, value: toks.slice(k + 1, b), post: toks.slice(b) };
            }
        }
        return null;
    }

    /**
     * labelLines rebuilds an untyped line from the lines it was made from
     * that read as "label: value" (labelOf), one line per frame and label:
     * the label words are literal and anchor it, the value is one capture
     * of its type, or the rest of the words between label and frame. Each
     * value is named from its label. Returns {lines, rest}: the new lines,
     * and the source lines with no label.
     */
    function labelLines(g, tl) {
        const by = new Map();
        const rest = [];
        (tl.src || []).forEach(L => {
            const lv = labelOf(L);
            if (!lv) return void rest.push(L);
            const key = [L.indent, lv.pre.length, ...lv.pre.map(t => t.text), ...lv.label.map(t => t.text), '|', ...lv.post.map(t => t.text)].join(' ');
            if (!by.has(key)) by.set(key, []);
            by.get(key).push({ L, lv });
        });
        const lines = [];
        by.forEach(list => {
            const { L, lv } = list[0];
            const n = new Set(list.map(x => x.lv.value.length));
            const name = uniqueName(g, nameOf(lv.label.map(t => t.text.replace(/:$/, '')).filter(w => w && w !== ':')) || 'value');
            const cap = n.size === 1 && n.has(1) ? capturePart(list.map(x => x.lv.value[0])) : { type: 'phrase' };
            const parts = lv.pre.map(t => ({ lit: t.text }))
                .concat(lv.label.map(t => ({ lit: t.text })))
                .concat([Object.assign({ name }, cap)])
                .concat(lv.post.map(t => ({ lit: t.text })));
            lines.push({ indent: L.indent, parts, src: list.map(x => x.L), from: tl.from });
        });
        return { lines, rest };
    }

    // Words that read as a state, never as text a line is anchored by:
    // VALUE_WORDS and these (#530).
    const STATE_WORDS = new Set(['timeout', 'fault', 'faulty', 'err-disabled', 'shutdown', 'blocked', 'blocking', 'forwarding', 'listening', 'learning',
        'standby', 'primary', 'secondary', 'master', 'slave', 'backup', 'idle', 'established', 'pass', 'passed', 'fail', 'failed', 'good', 'bad',
        'normal', 'present', 'absent', 'ready', 'running', 'stopped', 'open', 'closed', 'allow', 'deny', 'permit', 'static', 'dynamic',
        'reachable', 'unreachable', 'valid', 'invalid', 'complete', 'incomplete', 'no', 'n/a', 'na', 'unconfigured', 'configured', 'locked', 'unlocked']);

    /**
     * literalWords: the words v that capture p reads, the same in every
     * line of tl, may be literal text when no capture of tl can be typed
     * (#530): punctuation (a "/" between two cells), or words none of which
     * reads as a value: a state (VALUE_WORDS, STATE_WORDS: "up",
     * "disabled", "timeout") or a word in capitals ("DISABLED"). In a
     * table's row, only when the column is named for the word itself (the
     * table has no header but its first row: "access-group … in interface
     * …"): a column under a header of its own ("Admin", "INTERFACE") is a
     * field however often its value repeats; other samples fill it with
     * "down" or another interface. A line the same in every one of its
     * lines (all: no capture reads a value) is text whatever its words: it
     * then holds no value and goes to the void group, where another
     * device's line that differs is an unmatched line, not a value read
     * wrong.
     */
    function literalWords(tl, p, v, all) {
        const words = v.split(' ');
        if (all || words.every(w => FRAME.test(w))) return true;
        if (!tl.from && (p.name || '').replace(/_\d+$/, '') !== snake(v)) return false;
        return words.every(w => {
            const x = w.toLowerCase().replace(/[.,;:]+$/, '');
            return !VALUE_WORDS.has(x) && !STATE_WORDS.has(x) && !(/[A-Z]/.test(w) && !/[a-z]/.test(w));
        });
    }

    /**
     * typeLine gives tl's untyped captures the shapes of their values,
     * read by matching tl against the lines it was made from (#530). A
     * capture that is the same digit-free word in every one of two or more
     * lines is literal text when it is a "|" border, or when no capture can
     * be typed and literalWords allows it ("access-group … in interface
     * …"; never a state such as "up"). As resolveDoubles narrows, each
     * other capture in turn takes the shape that keeps tl off the most of
     * the other sample lines it matches (a header), the widest of those
     * that keep off as many. When none needs to and no literal word
     * anchors the line, every capture takes the widest shape its values
     * fit. Returns whether the line is now typed or anchored (false leaves
     * it as it was).
     */
    function typeLine(tl, lines, taken) {
        const src = new Set(tl.src || []);
        if (src.size === 0 || (budget && budget.out)) return false;
        const vars = tl.parts.filter(isVar);
        // Its own lines: those it was made from, and those it alone reads.
        // The others it matches are another line's (or the void group's).
        const own = [];
        let rest = [];
        lines.forEach(L => {
            const caps = simKeep(tl, L.raw);
            if (caps) (src.has(L) || !taken(L) ? own : rest).push(caps);
        });
        if (own.length === 0) return false;
        const valsOf = i => own.map(c => c[i]).filter(v => v !== '');
        const same = i => {
            const v = valsOf(i);
            return v.length > 1 && v.every(x => x === v[0]);
        };
        // Only a one-word capture takes a shape: a run of words of any
        // shape still matches gate 1's catch-all probes ("foo bar baz").
        const shapes = vars.map((p, i) => ((untypedPart(p) || weakPart(p)) && !p.rest && !multiWord(p.type) && !valsOf(i).some(v => / /.test(v)) ? strongShapes(valsOf(i)) : []));
        // The same digit-free word or words in every row (two or more) can be
        // literal text: a border (BORDER: "|") always; other words only
        // when no capture can be typed (literalWords), as a value the same
        // in every row (a status "up") is still a value.
        const constant = vars.map((p, i) => {
            const v = valsOf(i);
            return same(i) && v.length === own.length && !/\d/.test(v[0]) && !/  |\t/.test(v[0]) && !UNSAFE.test(v[0]) && !p.opt && !p.start && !p.prefix && !p.suffix && !p.join;
        });
        const typable = vars.some((p, i) => shapes[i].length > 0 && !constant[i]);
        const fixed = constant.map((c, i) => c && (BORDER.test(valsOf(i)[0]) || (!typable && literalWords(tl, vars[i], valsOf(i)[0], constant.every(Boolean)))));
        if (fixed.every(Boolean)) return false;
        if (!typable && !vars.some((p, i) => fixed[i] && valsOf(i)[0].split(' ').some(isAnchor))) return false;
        const pick = vars.map(() => '');
        vars.forEach((p, i) => {
            if (constant[i] || shapes[i].length === 0 || rest.length === 0) return;
            const fits = (sh, c) => (p.opt && c[i] === '') || shapeRegex(sh).test(c[i]);
            let best = null;
            shapes[i].forEach(sh => {
                const still = rest.filter(c => fits(sh, c));
                if (still.length < rest.length && (!best || still.length <= best.still.length)) best = { sh, still };
            });
            if (best) {
                pick[i] = best.sh;
                rest = best.still;
            }
        });
        // Nothing to keep off, and no word to anchor it: the widest shape
        // each capture's values fit.
        const anchors = vars.some((p, i) => fixed[i] && valsOf(i)[0].split(' ').some(isAnchor));
        if (!pick.some(Boolean) && !anchors) vars.forEach((p, i) => (pick[i] = shapes[i].length && !constant[i] ? shapes[i][shapes[i].length - 1] : ''));
        const saved = tl.parts.map(p => Object.assign({}, p));
        vars.forEach((p, i) => {
            const vals = valsOf(i);
            if (fixed[i]) {
                // The same word every time: literal text, not a field.
                Object.keys(p).forEach(k => delete p[k]);
                p.lit = vals[0];
                return;
            }
            const sh = pick[i];
            if (!sh) return;
            p.re = sh;
            p.type = 're';
        });
        // Words made literal between cells would leave a catch-all line.
        if (catchAll(tl) || untypedLine(tl)) {
            tl.parts = saved;
            return false;
        }
        return true;
    }

    /**
     * guardUntyped (#530): a data line made only of untyped captures with
     * no anchor word (untypedLine) matches nearly any line of its word
     * count, and so can take lines built for another group. It runs after
     * narrowing (resolveDoubles), so only lines narrowing left untyped are
     * changed. Each one is
     * - anchored: its lines that read as "label: value" (labelLines) get a
     *   line of their own per label;
     * - else typed from its values (typeLine), or anchored by its words
     *   that are the same in every line, when it is a table's row or its
     *   lines hold a digit;
     * - else, when its lines hold no digit, dropped: its lines another
     *   line reads are that line's, the others go to the void group (a
     *   constant legend line, a statement with no value).
     * A line none of these apply to stays as it was. Returns whether there
     * was a line to change.
     */
    function guardUntyped(ctx, groups, all) {
        // Nothing to change: skip the simulation below.
        if (!dataEntries(groups).some(e => untypedLine(e.tl))) return false;
        const sample = all.flat().filter(L => L.kind !== 'blank');
        let changed = false;
        // Which lines read which sample lines, as the template stood
        // before this pass (no simulation past the budget).
        const sim = !(budget && budget.out);
        const matches = sim ? matchMap(dataEntries(groups), sample) : new Map();
        const voids = new Set(ctx.voidLines);
        // taken: another line than tl reads L, or the void group does.
        const readBy = (tl, L) => (matches.get(L) || []).some(e => e.tl !== tl && !untypedLine(e.tl));
        const takenBy = tl => L => voids.has(L) || readBy(tl, L);
        const walk = gs => gs.forEach(g => {
            if (g.lines.some(untypedLine)) {
                changed = true;
                const seen = new Set();
                g.lines = g.lines.flatMap(tl => {
                    if (!untypedLine(tl)) return [tl];
                    const { lines, rest } = labelLines(g, tl);
                    // A start line matched each of these lines, so each
                    // opened a record: each label line still does.
                    if (isStart(tl)) lines.forEach(markStart);
                    if (rest.length === 0) return lines;
                    const left = Object.assign({}, tl, { src: rest });
                    const digitFree = rest.every(L => !/\d/.test(L.raw));
                    // A table's row is data: typed before it is left to the
                    // void group. A statement line with no digit is not.
                    if ((!tl.from || !digitFree || rest.every(L => L.cellRow)) && typeLine(left, sample, takenBy(tl))) return lines.concat([left]);
                    // A key=value line (eqGroup) is anchored by its literal
                    // key= words, layout and no cell text (#984): its rows
                    // are rows, digits or none ("type=yes disabled=yes").
                    if (digitFree && keyAnchored(tl)) return lines.concat([left]);
                    if (digitFree) {
                        // A line another data line reads already is that
                        // line's (folded into its group); the others go to
                        // the void group.
                        rest.filter(L => !readBy(tl, L)).forEach(L => addVoid(ctx, L, false));
                        return lines;
                    }
                    return lines.concat([left]);
                }).filter(tl => {
                    const k = lineShape(tl);
                    if (seen.has(k)) return false;
                    seen.add(k);
                    return true;
                });
            }
            walk(g.children);
        });
        walk(groups);
        return changed;
    }

    /** simKeep matches tl against a sample line as simMatch does, and drops a match an exclude() drops. */
    function simKeep(tl, raw) {
        const caps = simMatch(tl, raw);
        if (!caps) return null;
        const vars = tl.parts.filter(isVar);
        return vars.some((p, i) => excludes(p, caps[i])) ? null : caps;
    }

    /** excludes: capture p has an exclude() that drops a match where it reads v. */
    function excludes(p, v) {
        if (v === undefined || v === null) return false;
        // (notequal(), #889: the whole value only.)
        if (p.notequal && p.notequal.includes(v)) return true;
        return !!p.exclude && p.exclude.some(w => holds(p, v, w));
    }

    /**
     * holds: header word w drops capture p's value v. A capture of one
     * word of a character class (wordShape) drops the whole word only
     * (#688): its pattern is the words other than w. Any other capture
     * keeps TTP's exclude(), which drops every value holding w.
     */
    function holds(p, v, w) {
        return wholeMode(p) ? v === w : v.includes(w);
    }

    /**
     * wholeMode: capture p's excludes drop whole values (#688): its
     * pattern has a wordShape, and no exclude of it is TTP's exclude()
     * (subExclude: a header value too long to write as a whole word,
     * headerWord).
     */
    function wholeMode(p) {
        return !p.subExclude && !!wordShape(p);
    }

    // ------------------------------------------- whole-word excludes (#688)

    // TTP's exclude("Port") drops every value holding "Port" ("Portal",
    // "Port-channel1"), so a row with such a value, unseen in the samples,
    // is lost without a word. Lookahead (?!Port) is not gottp's (RE2), and
    // exclude_re() and notequal() are outside the allowlist; so a capture
    // of one word of a character class (WORD, "[^\s:]+", "[A-Z][a-z]+",
    // "[A-Za-z][A-Za-z_-]*") reads a <vars> regex of the words of its
    // pattern other than its header words (NOT_PORT), written with "|"
    // (notWordsRegex). Its header line then matches no data line at all.
    const CLASS_RE = String.raw`\\S|\[\^?(?:\\.|[^\]\\])+\]`;
    const WORD_SHAPE = new RegExp(`^(${CLASS_RE})(?:(${CLASS_RE})([+*])|\\+)$`);
    const wordClasses = new Map();

    /**
     * charClass is a regex character class (\S, [...] or [^...]) as
     * {src, neg, body, test}, or null when it holds a space or tab, or is
     * a listed class with a character past ASCII (written less some
     * characters only as ASCII ranges).
     */
    function charClass(src) {
        if (wordClasses.has(src)) return wordClasses.get(src);
        let c = null;
        const neg = src === '\\S' || src.startsWith('[^');
        const body = src === '\\S' ? '\\s' : src.slice(neg ? 2 : 1, -1);
        let test = null;
        try {
            test = new RegExp(`^[${neg ? '^' : ''}${body}]$`);
        } catch (e) {
            test = null;
        }
        if (test && !test.test(' ') && !test.test('\t')) {
            let ascii = true;
            for (let i = 0x80; !neg && ascii && i <= 0xffff; i++) if (test.test(String.fromCharCode(i))) ascii = false;
            if (ascii) c = { src, neg, body, test };
        }
        wordClasses.set(src, c);
        return c;
    }

    /** classLess is class c less the characters chars, as a class, or null when nothing is left. */
    function classLess(c, chars) {
        const esc = ch => (/[\\\]\[^-]/.test(ch) ? '\\' + ch : ch);
        const less = [...new Set(chars)].filter(ch => c.test.test(ch));
        if (!less.length) return c.src;
        if (c === SPACE_CLASS) return null;
        if (c.neg) return `[^${c.body}${less.map(esc).join('')}]`;
        const keep = [];
        for (let i = 0x21; i < 0x7f; i++) if (c.test.test(String.fromCharCode(i)) && !less.includes(String.fromCharCode(i))) keep.push(i);
        if (!keep.length) return null;
        let out = '';
        for (let k = 0; k < keep.length;) {
            let j = k;
            while (j + 1 < keep.length && keep[j + 1] === keep[j] + 1) j++;
            const a = esc(String.fromCharCode(keep[k]));
            const b = esc(String.fromCharCode(keep[j]));
            out += j - k >= 2 ? `${a}-${b}` : j > k ? a + b : a;
            k = j + 1;
        }
        return `[${out}]`;
    }

    // The space between a cell's words, as a class (wordShape).
    const SPACE_CLASS = { src: ' ', neg: false, body: ' ', test: /^ $/ };

    /**
     * wordShape is capture p's pattern as a small automaton, {start,
     * states, opt}: each state's steps ({cls, to}, on characters of a
     * class, disjoint), whether a value may end there (end), and tail, the
     * regex of the rest of a value from there. Two kinds: one word of
     * character classes (WORD, "[^\s:]+": a character of A, then of B,
     * min characters at least), and a table cell of such words one space
     * apart ("\S+(?: \S+)*", #513). Null for any other capture: typed,
     * lazy (ORPHRASE), of a bounded number of words, glued, or with text
     * around it.
     */
    function wordShape(p) {
        if (!p || p.lit !== undefined || p.prefix || p.suffix || p.glue || p.rest || p.span || p.keyName) return null;
        const key = [p.type, p.re, !!p.opt, !!p.noDigit, !!p.noEq, !!p.letters, p.words ? p.words.join(',') : ''].join('\u0000');
        if (!wordShapes.has(key)) wordShapes.set(key, wordShapeOf(p));
        return wordShapes.get(key);
    }
    const wordShapes = new Map();

    /** wordShapeOf is wordShape, uncached. */
    function wordShapeOf(p) {
        if (p.type === 'cell') {
            if (p.opt || p.letters || (p.words && !(p.words[0] === 1 && p.words[1] === Infinity))) return null;
            const C = charClass(p.noDigit ? '[^\\s\\d]' : p.noEq ? '[^\\s=]' : '\\S');
            return {
                start: 's',
                opt: false,
                states: {
                    s: { steps: [{ cls: C, to: 'w' }], end: false },
                    w: { steps: [{ cls: C, to: 'w' }, { cls: SPACE_CLASS, to: 'sp' }], end: true, tail: `${C.src}*(?: ${C.src}+)*` },
                    sp: { steps: [{ cls: C, to: 'w' }], end: false, tail: `${C.src}+(?: ${C.src}+)*` },
                },
            };
        }
        if (p.words) return null;
        // A word holding a character of a listed class X ("\S*[A-Za-z]\S*",
        // a digit-bearing word): none read yet (n), or one read (x).
        const held = p.type === 'digit' && !p.opt ? ['', '\\d'] : p.type === 're' && typeof p.re === 'string' && !p.opt && /^\\S\*(\[[^\^\]][^\]]*\])\\S\*$/.exec(p.re);
        if (held) {
            const X = charClass(held[1] === '\\d' ? '[\\d]' : held[1]);
            const N = X && charClass(`[^\\s${X.body}]`);
            if (!X || !N || X.neg) return null;
            const S = charClass('\\S');
            return {
                start: 'n',
                opt: false,
                states: {
                    n: { steps: [{ cls: X, to: 'x' }, { cls: N, to: 'n' }], end: false, tail: `${N.src}*${X.src}${S.src}*` },
                    x: { steps: [{ cls: S, to: 'x' }], end: true, tail: `${S.src}*` },
                },
            };
        }
        let re;
        if (p.type === 'word') {
            // (An optional word is written (?:\S+)?, digits or not: renderLine.)
            if (p.opt && p.noDigit) return null;
            re = p.noDigit ? '[^\\s\\d]+' : '\\S+';
        } else if (p.type === 're' && typeof p.re === 'string') re = p.re;
        else return null;
        const m = WORD_SHAPE.exec(re);
        if (!m) return null;
        const A = charClass(m[1]);
        const B = charClass(m[2] || m[1]);
        if (!A || !B) return null;
        const min = m[2] && m[3] === '+' ? 2 : 1;
        // State d: d characters read (min at most).
        const states = {};
        for (let d = 0; d <= min; d++) {
            const k = min - d;
            states[d] = { steps: [{ cls: d === 0 ? A : B, to: Math.min(d + 1, min) }], end: d >= min, tail: k <= 0 ? `${B.src}*` : k === 1 ? `${B.src}+` : `${B.src}{${k},}` };
        }
        return { start: 0, states, opt: !!p.opt };
    }

    /** shapeReads: shape's pattern reads the whole of w. */
    function shapeReads(shape, w) {
        let q = shape.start;
        for (const ch of w) {
            const step = shape.states[q].steps.find(x => x.cls.test.test(ch));
            if (!step) return false;
            q = step.to;
        }
        return shape.states[q].end;
    }

    /**
     * notWordsRegex is the regex of the values of shape other than words:
     * from a tree of the words' characters, at each step a character none
     * of them has next (then any rest of a value), or the next character
     * of one of them; a value may end where none of words ends. Null when
     * no value is left.
     */
    function notWordsRegex(shape, words) {
        const root = { kids: new Map(), end: false };
        words.forEach(w => {
            let n = root;
            for (const ch of w) {
                if (!n.kids.has(ch)) n.kids.set(ch, { kids: new Map(), end: false });
                n = n.kids.get(ch);
            }
            n.end = true;
        });
        const lit = ch => ch.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
        const group = alts => (alts.length === 1 ? alts[0] : `(?:${alts.join('|')})`);
        // A character of a class, then the rest of a value from state to.
        const then = (cls, to) => {
            const tail = shape.states[to].tail;
            return tail.startsWith(`${cls}*`) ? `${cls}+${tail.slice(cls.length + 1)}` : cls + tail;
        };
        // The rest of a value at node n, in state q.
        const rec = (n, q) => {
            const st = shape.states[q];
            const kids = [...n.kids.keys()].sort();
            const alts = [];
            st.steps.forEach(({ cls, to }) => {
                const other = classLess(cls, kids);
                if (other) alts.push(then(other, to));
            });
            kids.forEach(ch => {
                const step = st.steps.find(x => x.cls.test.test(ch));
                if (!step) return;
                const r = rec(n.kids.get(ch), step.to);
                if (r.alts.length) alts.push(lit(ch) + (r.nullable ? `(?:${r.alts.join('|')})?` : group(r.alts)));
                else if (r.nullable) alts.push(lit(ch));
            });
            return { alts, nullable: st.end && !n.end };
        };
        const r = rec(root, shape.start);
        if (!r.alts.length) return null;
        const body = `(?:${r.alts.join('|')})`;
        return shape.opt ? `(?:${body})?` : body;
    }

    /**
     * notWordVars names the <vars> regex each capture with whole-word
     * excludes reads (p.notVar, NOT_<WORD>; one name per regex), and
     * returns them, name → regex.
     */
    function notWordVars(groups) {
        const names = new Map();
        const used = new Set([OPT_MAC, PIPE_NO_NUMBER_VAR, 'OPT_' + PIPE_NO_NUMBER_VAR]);
        const out = new Map();
        dataEntries(groups).forEach(({ tl }) => tl.parts.forEach(p => {
            delete p.notVar;
            if (!isVar(p) || !p.exclude || !p.exclude.length || p.subExclude) return;
            const shape = wordShape(p);
            if (!shape) return;
            // A word its pattern never reads is no exclude ("type" on
            // [A-Z][a-z]+): with none left, the capture is written as it is.
            const words = p.exclude.filter(w => shapeReads(shape, w));
            if (!words.length) {
                p.notVar = '';
                return;
            }
            const re = notWordsRegex(shape, words);
            if (!re) return;
            if (!names.has(re)) {
                const name = freeName(used, 'NOT_' + words.map(w => w.toUpperCase().replace(/[^A-Z0-9]+/g, '_').replace(/^_+|_+$/g, '')).join('_OR_'));
                names.set(re, name);
                out.set(name, re);
            }
            p.notVar = names.get(re);
        }));
        return out;
    }

    /**
     * headerWord is the exclude that keeps capture p off a header line
     * where it reads v, {w, sub}: in whole mode v itself (#688: "Key
     * Name", never "Key", for a cell), else v's first word as TTP's
     * exclude() (sub), which drops every value holding it. A value of
     * more than MAX_WHOLE_WORDS words or MAX_WHOLE_LENGTH characters (a
     * sentence, not a header cell) is a sub exclude, which a capture with
     * a whole one already can't take (null): its whole ones would become
     * sub ones. Under allowlist v6 (#889), ne is the cells of the table
     * header line v is read on: a value a sub exclude would read that is
     * one whole cell of ne, in notequal()'s argument form
     * (notequalText) is a notequal() of v instead (ne), which drops that
     * exact value only, so a data value holding the word stays.
     */
    function headerWord(p, v, ne = null) {
        if (!wholeMode(p)) return ne && ne.includes(v) && notequalText(v) ? { w: v, sub: false, ne: true } : { w: v.split(' ')[0], sub: true };
        if (v.split(' ').length <= MAX_WHOLE_WORDS && v.length <= MAX_WHOLE_LENGTH) return { w: v, sub: false };
        return p.exclude && p.exclude.length ? null : { w: v.split(' ')[0], sub: true };
    }

    const MAX_WHOLE_WORDS = 4;
    const MAX_WHOLE_LENGTH = 40;

    /** addHeaderWord adds headerWord's exclude h to capture p (sub: as TTP's exclude()). */
    function addHeaderWord(p, h) {
        if (h.ne) {
            p.notequal = (p.notequal || []).filter(x => x !== h.w).concat([h.w]);
            return;
        }
        if (h.sub && wordShape(p)) p.subExclude = true;
        addExclude(p, h.w);
    }

    /** guards is how many exclude()s and notequal()s capture p has. */
    function guards(p) {
        return (p.exclude || []).length + (p.notequal || []).length;
    }

    /** addExclude adds exclude("<w>") to capture p, after any it has (#590). */
    function addExclude(p, w) {
        p.exclude = (p.exclude || []).filter(x => x !== w).concat([w]);
    }

    // Value shapes a word capture can take to keep off another group's
    // lines (#521), narrowest first. None matches a run of words with spaces
    // or the empty string, so none is a catch-all.
    const SHAPES = ['[a-z]+', '[A-Z]+', '[A-Z][a-z]+', '[A-Za-z]+', '[A-Za-z][A-Za-z_-]*', '[^\\s\\d]+', '\\S*[A-Za-z]\\S*', '[^\\s:]+'];

    /**
     * shapesFor is the shapes to try for a word capture with these values:
     * the word two or more different values start with ("interface=" in
     * "interface=ether4" and "interface=lan-bridge"), then SHAPES.
     */
    function shapesFor(vals) {
        let pre = vals[0] || '';
        vals.forEach(v => {
            while (!v.startsWith(pre)) pre = pre.slice(0, -1);
        });
        const m = pre.match(/^[A-Za-z][A-Za-z_-]*[=:]?/);
        const out = [];
        if (m && m[0].length >= 2 && new Set(vals).size > 1) out.push(m[0].replace(/[-.*+?^${}()|[\]\\]/g, '\\$&') + '\\S*');
        return out.concat(SHAPES);
    }

    /**
     * matchMap simulates every data template line against every sample
     * line: per line, the entries whose line matches it (with exclude()).
     */
    function matchMap(entries, lines, index = matchIndex(entries)) {
        const out = new Map();
        lines.forEach(L => {
            const es = index.candidates(L).filter(e => simKeep(e.tl, L.raw));
            if (es.length) out.set(L, es);
        });
        return out;
    }

    /**
     * matchIndex indexes data template lines by what a sample line must
     * have for them to match it, so matchMap tries only those that can
     * (#523): a line with no phrase by its indent, word count and first
     * word when that is a literal; a line with a phrase by its indent and
     * least word count. candidates(L) gives them in template order.
     */
    function matchIndex(entries) {
        const exact = new Map(); // indent|words → {first: Map(word → [i]), any: [i]}
        const phrased = new Map(); // indent → [{i, min}]
        entries.forEach((e, i) => {
            const { parts, fixed } = simParts(e.tl);
            if (parts.length === 0) return;
            if (fixed < parts.length) {
                if (!phrased.has(e.tl.indent)) phrased.set(e.tl.indent, []);
                phrased.get(e.tl.indent).push({ i, min: simParts(e.tl).need });
                return;
            }
            const k = e.tl.indent + '\u0000' + parts.length;
            if (!exact.has(k)) exact.set(k, { first: new Map(), any: [] });
            const b = exact.get(k);
            if (parts[0].lit !== undefined) {
                if (!b.first.has(parts[0].lit)) b.first.set(parts[0].lit, []);
                b.first.get(parts[0].lit).push(i);
            } else {
                b.any.push(i);
            }
        });
        return {
            candidates(L) {
                const s = simLine(L.raw);
                const n = s.toks.length;
                const at = [];
                const b = exact.get(s.indent + '\u0000' + n);
                if (b) {
                    at.push(...b.any);
                    if (n > 0 && b.first.has(s.toks[0].text)) at.push(...b.first.get(s.toks[0].text));
                }
                (phrased.get(s.indent) || []).forEach(x => {
                    if (x.min <= n) at.push(x.i);
                });
                return at.sort((a, c) => a - c).map(i => entries[i]);
            },
        };
    }

    /**
     * resolveDoubles keeps each sample line to one group where it can
     * (#521). Where template lines of two groups match one sample line,
     * and the line it was made from matches it in an open record (TTP
     * keeps that match), the other group's line takes the narrowest shape
     * (shapesFor) on its word captures that keeps every line it matches
     * alone and drops the other group's. A line no shape separates stays:
     * gate 1 reports the double match.
     */
    function resolveDoubles(groups, all) {
        const entries = dataEntries(groups);
        const lines = all.flat().filter(L => L.kind !== 'blank');
        const matches = matchMap(entries, lines);
        // The matches TTP keeps: only those can own a line.
        const usedBy = new Map();
        simRecords(groups, all, matches, (e, L) => {
            if (!usedBy.has(L)) usedBy.set(L, new Set());
            usedBy.get(L).add(e);
        });
        const stolen = new Map(); // entry → sample lines of other groups it matches
        const kept = new Map(); // entry → the other sample lines it matches
        matches.forEach((es, L) => {
            // (A row in doubt keeps its double match, #513.)
            if (L.inDoubt) return;
            const owners = es.filter(e => (e.tl.src || []).includes(L) && usedBy.has(L) && usedBy.get(L).has(e));
            const ownGroups = new Set(owners.map(e => e.g));
            es.forEach(e => {
                const other = new Set(es.map(x => x.g)).size > 1 && owners.length > 0 && !ownGroups.has(e.g);
                const m = other ? stolen : kept;
                if (!m.has(e)) m.set(e, []);
                m.get(e).push(L);
            });
        });
        stolen.forEach((ls, e) => {
            const tl = e.tl;
            // Its own lines: every line it matches that no other group's
            // line was made from. A shape must keep all of them.
            const own = (kept.get(e) || []).map(L => simKeep(tl, L.raw));
            let rest = ls.map(L => simKeep(tl, L.raw));
            const vars = tl.parts.filter(isVar);
            if (own.length) {
                for (let i = 0; i < vars.length && rest.length; i++) {
                    // A table cell keeps to the word counts of its own values
                    // (#513), when that drops some of the other group's lines.
                    // One word is a word capture, narrowed further below.
                    if (vars[i].type === 'cell' && !vars[i].opt) {
                        const n = c => c[i].split(' ').length;
                        const lo = Math.min(...own.map(n));
                        const hi = Math.max(...own.map(n));
                        const still = rest.filter(c => n(c) >= lo && n(c) <= hi);
                        if (still.length < rest.length) {
                            if (hi === 1) vars[i].type = 'word';
                            else vars[i].words = [lo, hi];
                            rest = still;
                        }
                        // Words with no digit, when none of its values has
                        // one and that drops more of the other lines (#520).
                        const digitless = c => !/\d/.test(c[i]);
                        if (vars[i].type === 'cell' && own.every(digitless) && rest.some(c => !digitless(c))) {
                            vars[i].noDigit = true;
                            rest = rest.filter(digitless);
                        }
                    }
                    if (vars[i].type !== 'word') continue;
                    // An optional cell (#513) is narrowed by its values that
                    // aren't empty, and still matches nothing.
                    const opt = !!vars[i].opt;
                    const mine = own.filter(c => !opt || c[i] !== '');
                    if (mine.length === 0) continue;
                    const fits = (re, c) => (opt && c[i] === '') || re.test(c[i]);
                    let best = null;
                    shapesFor(mine.map(c => c[i])).forEach(sh => {
                        const re = shapeRegex(sh);
                        if (!mine.every(c => re.test(c[i]))) return;
                        const still = rest.filter(c => fits(re, c));
                        // Of shapes that drop as many, the widest (the last): it keeps
                        // more of the values a new sample may bring.
                        if (still.length < rest.length && (!best || still.length <= best.still.length)) best = { sh, still };
                    });
                    if (best) {
                        vars[i].type = 're';
                        vars[i].re = best.sh;
                        rest = best.still;
                    }
                }
            }
        });
    }

    /**
     * checkExcludes keeps an exclude() only where gate 1's allowlist allows
     * it (#522): its word must be on a sample line only the void group
     * matches. Removing one can make another line a data line, so it runs
     * until nothing changes.
     */
    function checkExcludes(ctx, groups, lines) {
        const voidKey = L => L.indent + L.tokens.map(t => t.text).join(' ');
        const voids = new Set(ctx.voidLines.map(voidKey));
        const entries = dataEntries(groups);
        const excluded = () => entries.flatMap(e => e.tl.parts.filter(p => isVar(p) && (p.exclude || p.notequal)));
        const index = matchIndex(entries);
        for (let round = 0; round < 8 && excluded().length; round++) {
            const matches = matchMap(entries, lines.filter(L => voids.has(voidKey(L))), index);
            const ignored = lines.filter(L => voids.has(voidKey(L)) && !matches.has(L));
            let changed = false;
            // (notequal(), #889: the same condition, ignored-header-text.)
            excluded().filter(p => p.notequal).forEach(p => {
                const keep = p.notequal.filter(w => ignored.some(L => L.raw.includes(w)));
                if (keep.length < p.notequal.length) {
                    if (keep.length) p.notequal = keep;
                    else delete p.notequal;
                    changed = true;
                }
            });
            excluded().filter(p => p.exclude).forEach(p => {
                const keep = p.exclude.filter(w => ignored.some(L => L.raw.includes(w)));
                if (keep.length < p.exclude.length) {
                    if (keep.length) p.exclude = keep;
                    else {
                        delete p.exclude;
                        delete p.subExclude;
                    }
                    changed = true;
                }
            });
            if (!changed) break;
        }
    }

    // ------------------------------------------------ anchoring (#521)

    // The void group, as the group of its lines in the simulation.
    const VOID_GROUP = { name: '', void: true, lines: [], children: [] };

    /**
     * voidEntries is the void group's lines as simulation lines, one per
     * distinct line: literal words (a digit run in one matches any digits,
     * as TTP's does), or a separator regex per word.
     */
    function voidEntries(ctx) {
        const out = [];
        const seen = new Set();
        const esc = s => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
        ctx.voidLines.forEach(L => {
            const text = ctx.voidTextOf && ctx.voidTextOf.get(L);
            if (!text || seen.has(text) || !ctx.voids.has(text)) return;
            seen.add(text);
            const sep = !/\{\{ _start_(?: \| _exact_)? \}\}$/.test(text);
            // (An _exact_ line's digits are literal, #820.)
            const exact = text.endsWith('{{ _start_ | _exact_ }}');
            const parts = L.tokens.map(t => {
                if (sep) return { name: '_ignore', type: 're', re: sepRegex(t.text).replace(/\\\\/g, '\\') };
                if (/\d/.test(t.text) && !UNSAFE.test(t.text) && !exact) return { name: '_ignore', type: 're', re: t.text.replace(/\d+|\D+/g, x => (/\d/.test(x) ? '\\d+' : esc(x))) };
                return { lit: t.text };
            });
            out.push({ tl: { indent: L.indent, parts, src: [] }, g: VOID_GROUP, text });
        });
        return out;
    }

    // Shapes a digit-bearing word capture can take to keep off another
    // line (#521), narrowest first: a word that starts with no digit, one
    // that holds something other than digits. Each takes every word of
    // the values' own kind ("Gi0/1", "13-02072") and none of a plain
    // number's.
    const DIGIT_SHAPES = ['[^\\s\\d]\\S*', '\\S*[^\\s\\d]\\S*'];

    /**
     * narrowShapes is the shapes capture p of a line may take, narrowest
     * first, given the values it reads on its own lines: a word's value
     * shapes (shapesFor), a digit-bearing word's prefix and its common
     * shape when its values share one (shapeOf: "Gi\d+/\d+"), then
     * DIGIT_SHAPES. None takes a run of words or nothing, so none is a
     * catch-all.
     */
    function narrowShapes(p, vals) {
        if (p.lit !== undefined || p.rest || p.span || p.opt || p.type === 'quoted' || p.type === 'pcell' || vals.some(v => / /.test(v))) return [];
        if (p.type === 'word' || (p.type === 're' && (genericRe(p.re) || WEAK_SHAPES.has(p.re)))) return shapesFor(vals);
        if (p.type !== 'digit') return [];
        const out = shapesFor(vals).slice(0, new Set(vals).size > 1 && /^[A-Za-z]/.test(vals[0]) ? 1 : 0).filter(sh => !SHAPES.includes(sh));
        const sh = new Set(vals.map(shapeOf));
        if (sh.size === 1) out.push([...sh][0]);
        return out.concat(DIGIT_SHAPES);
    }

    /**
     * narrowLine gives tl's captures the narrowest shapes that keep every
     * line it reads as its own (own: their captures) and drop the others
     * (rest), as resolveDoubles does, also on digit-bearing words and on a
     * last phrase or cell by its word counts. It changes tl only when that
     * drops every other line, and returns whether it did.
     */
    function narrowLine(tl, own, rest) {
        if (own.length === 0 || rest.length === 0) return false;
        const vars = tl.parts.filter(isVar);
        const saved = vars.map(p => Object.assign({}, p));
        const restore = () => vars.forEach((p, i) => {
            Object.keys(p).forEach(k => delete p[k]);
            Object.assign(p, saved[i]);
        });
        const counted = p => (p.type === 'cell' || (p.type === 'phrase' && p === tl.parts[tl.parts.length - 1])) && !p.opt;
        // Single words' shapes (narrowShapes), as resolveDoubles does.
        const shapes = left => {
            for (let i = 0; i < vars.length && left.length; i++) {
                const p = vars[i];
                if (counted(p)) continue;
                const mine = own.map(c => c[i]);
                let best = null;
                narrowShapes(p, mine).forEach(sh => {
                    const re = shapeRegex(sh);
                    if (!mine.every(v => re.test(v))) return;
                    const still = left.filter(c => re.test(c[i]));
                    if (still.length < left.length && (!best || still.length <= best.still.length)) best = { sh, still };
                });
                if (best) {
                    p.type = 're';
                    p.re = best.sh;
                    left = best.still;
                }
            }
            return left;
        };
        // A last phrase's or a cell's word count: the widest range that
        // holds its own values' counts and none of the other lines' it can
        // drop, open above when no longer line clashes (#592 review), not
        // the count of these values' words.
        const counts = left => {
            for (let i = 0; i < vars.length && left.length; i++) {
                const p = vars[i];
                if (!counted(p)) continue;
                const n = v => v.split(' ').length;
                const lo = Math.min(...own.map(c => n(c[i])));
                const hi = Math.max(...own.map(c => n(c[i])));
                const theirs = left.map(c => n(c[i]));
                const below = theirs.filter(k => k < lo);
                const above = theirs.filter(k => k > hi);
                if (below.length + above.length === 0) continue;
                const from = below.length ? Math.max(...below) + 1 : 1;
                const to = above.length ? Math.min(...above) - 1 : Infinity;
                left = left.filter(c => n(c[i]) >= lo && n(c[i]) <= hi);
                delete p.words;
                if (to === 1) p.type = 'word';
                else {
                    p.type = 'cell';
                    p.words = [from, to];
                }
            }
            return left;
        };
        // Narrow only as the clash needs (#592 review): shapes alone, else
        // word counts alone, else (on a line a literal word anchors) both.
        // A line no literal word anchors is never fitted on both: a shape
        // of these values and a count of their words together fit it to
        // these samples' rows ("rr_servers | re("[A-Z][a-z]+")" and a
        // two-word "member").
        const worded = tl.parts.some(p => !isVar(p) && p.lit.split(/[ \t]+/).some(isAnchor));
        const tries = [l => shapes(l), l => counts(l)].concat(worded ? [l => counts(shapes(l))] : []);
        for (const t of tries) {
            if (t(rest).length === 0) return true;
            restore();
        }
        return false;
    }

    /**
     * excludeVoid adds exclude("<word>") to tl for each of lines (lines
     * the void group ignores that tl matches too): on the first capture
     * that reads a plain word there that none of its own values (own)
     * holds. Chained when a capture already has one (#590). It changes tl
     * only when that drops every one of lines with two new words at most,
     * and returns whether it did.
     */
    function excludeVoid(tl, own, lines, isValue) {
        const vars = tl.parts.filter(isVar);
        const saved = vars.map(p => p.exclude && p.exclude.slice());
        const savedSub = vars.map(p => p.subExclude);
        const ok = lines.every(L => {
            const caps = simKeep(tl, L.raw);
            if (!caps) return true;
            for (let i = 0; i < vars.length; i++) {
                const v = caps[i];
                if (!v || vars[i].prefix || vars[i].suffix || !/^[A-Za-z][A-Za-z0-9 _/-]*$/.test(v)) continue;
                const h = headerWord(vars[i], v);
                // Not a word that is a value (#592 review): one a data line
                // reads anywhere, or the value of a label (valueLike).
                if (!h || own.some(c => (h.sub ? (c[i] || '').includes(h.w) : c[i] === h.w)) || valueLike(tl, vars[i], h.w, isValue)) continue;
                addHeaderWord(vars[i], h);
                return true;
            }
            return false;
        });
        // Two new words at most: a line that needs more matches too much
        // to be kept off by naming what it must not read.
        const added = vars.reduce((n, p, i) => n + (p.exclude || []).length - (saved[i] || []).length, 0);
        if (ok && added <= MAX_NEW_EXCLUDES) return true;
        vars.forEach((p, i) => {
            if (saved[i]) p.exclude = saved[i];
            else delete p.exclude;
            if (savedSub[i]) p.subExclude = true;
            else delete p.subExclude;
        });
        return false;
    }

    const MAX_NEW_EXCLUDES = 2;
    // The most exclude()s placeExcludes chains on one capture (#590).
    const MAX_CHAIN = 2;

    /** lineKind is a sample line's indent and the type of each of its words (tokType). */
    function lineKind(L) {
        return L.indent + '|' + L.tokens.map(t => tokType(t.text)).join(' ');
    }

    /** genericNames counts tl's captures named for no label: col3, value_2, name_4. */
    function genericNames(tl) {
        return tl.parts.filter(p => isVar(p) && /^(?:col|value|name)(?:_?\d+)?$/.test(p.name)).length;
    }

    /**
     * litWords counts the words of tl's literal text that are no label:
     * the sample text a line holds that a new value may not have. A label
     * is literal text that ends in ":" or "=" ("fast processed:"); a word
     * of punctuation ("[") is no word.
     */
    function litWords(tl) {
        let n = 0;
        let run = [];
        const end = () => {
            if (run.length && !/[:=]$/.test(run[run.length - 1].trim())) n += run.join(' ').split(/[ \t]+/).filter(w => /[A-Za-z0-9]/.test(w)).length;
            run = [];
        };
        tl.parts.forEach(p => (isVar(p) ? end() : run.push(p.lit)));
        end();
        return n;
    }

    /** breadth scores how much tl's captures take: a run of words 3, a word 2, a typed value 1. */
    function breadth(tl) {
        return tl.parts.filter(isVar).reduce((n, p) => n + (multiWord(p.type) ? 3 : p.type === 'word' || (p.type === 're' && (genericRe(p.re) || WEAK_SHAPES.has(p.re))) ? 2 : 1), 0);
    }

    /**
     * generalCopy: of e, a line left out as a second copy, and x, the line
     * that reads its lines in its stead, e is the more general (#592
     * review): fewer words of literal text ("Mau Type = {{ mau_type |
     * ORPHRASE }}" against "Mau Type = {{ mau_type }} - Two-pair Category
     * {{ n }} UTP half duplex mode"), else captures that take more. x then
     * takes e's form, when that reads every line x reads (xs), at x's
     * indent, with names none of x's group's other lines has, and neither
     * starts a record or collects a list.
     */
    function generalCopy(e, x, xs) {
        const a = litWords(e.tl);
        const b = litWords(x.tl);
        if (a > b || (a === b && breadth(e.tl) <= breadth(x.tl))) return false;
        if (e.tl.indent !== x.tl.indent || [e.tl, x.tl].some(tl => tl.parts.some(p => p.start || p.join))) return false;
        if (!xs.every(L => simKeep(e.tl, L.raw))) return false;
        const taken = new Set(x.g.lines.filter(tl => tl !== x.tl).flatMap(tl => tl.parts.filter(isVar).map(p => p.name)));
        return !e.tl.parts.some(p => isVar(p) && taken.has(p.name));
    }

    /**
     * anchorLines is the last check of the lines the heuristic emits
     * (#521): every data line and every void line is simulated against
     * every sample line, and no sample line may be matched by lines of two
     * groups (gate 1's double-match). A sample line belongs to the void
     * group when the void group was given it, else to the group of the
     * line made from it (of several, the one with the fewest generic
     * names), else to the first line that reads it. Each line that matches
     * another group's sample line is, in turn:
     * - narrowed: its captures take the narrowest shapes of its own values
     *   that drop all the other lines (narrowLine), unless those lines are
     *   of the kind of its own (lineKind: the same table's rows, however
     *   two groups split them);
     * - else, when those lines are the void group's and hold a digit (a
     *   value the void group was given), no other data line reads them
     *   and a literal word anchors the line, they are taken from the void
     *   group: the line reads them;
     * - else, when those lines are the void group's, given exclude() of a
     *   word it reads there, two new words at most (excludeVoid);
     * - else left out, unless it opens its group's records: a data line
     *   that owns none of the lines it reads, or whose lines another line
     *   reads in its stead (readsAlso: a second copy of a table under
     *   another group), and a void line that holds a digit (a value the
     *   void group was given) whose lines data lines read;
     * - else, when none of these applies to any line, a second copy
     *   (#605): a line whose every sample line another group's start
     *   line reads, capturing every value it does there, is left out, as
     *   long as it opens no group with other lines; selfCheck undoes this
     *   unless no double match is left and no line goes unread;
     * - else kept: gate 1 reports the double match.
     * It runs until nothing changes (six rounds, more while a copy left
     * out may still pay).
     */
    // The most rounds of anchorLines: one line is changed or left out a
    // round, and a table's rows read by copies in several groups need one
    // each (#605). Six without a copy left out, as before.
    const ANCHOR_ROUNDS = 24;

    function anchorLines(ctx, groups, all) {
        const lines = all.flat().filter(L => L.kind !== 'blank');
        for (let round = 0; round < ANCHOR_ROUNDS; round++) {
            // Past the rounds the pass had before #605, only while a copy
            // left out may still pay (selfCheck undoes the rounds when not).
            if (round >= 6 && !ctx.restore) break;
            // Copies left out spend at most half the simulation budget left
            // when the first went: past that, they go back and no more go.
            if (ctx.restore && budget && budget.steps > ctx.spareLimit) {
                ctx.restore();
                ctx.restore = null;
                ctx.noSpares = true;
                return;
            }
            const voidSet = new Set(ctx.voidLines);
            const data = dataEntries(groups);
            const entries = data.concat(voidEntries(ctx));
            const matches = matchMap(entries, lines);
            const reads = new Map();
            const stolen = new Map();
            const ownerOf = new Map();
            const push = (m, k, v) => (m.has(k) ? m.get(k).push(v) : m.set(k, [v]));
            matches.forEach((es, L) => {
                es.forEach(e => push(reads, e, L));
                // (A row in doubt keeps its double match, #513.)
                if (new Set(es.map(e => e.g)).size < 2 || L.inDoubt) return;
                // Of the lines made from it, the one whose names say most
                // (fewest generic names), the first of those.
                const makers = es.filter(e => e.g !== VOID_GROUP && (e.tl.src || []).includes(L));
                const maker = makers.reduce((a, e) => (!a || genericNames(e.tl) < genericNames(a.tl) ? e : a), null);
                const owner = voidSet.has(L) ? VOID_GROUP : maker ? maker.g : (es.find(e => e.g !== VOID_GROUP) || es[0]).g;
                ownerOf.set(L, owner);
                es.forEach(e => {
                    if (e.g !== owner) push(stolen, e, L);
                });
            });
            if (stolen.size === 0) return;
            let changed = false;
            let values = null;
            const isValue = w => (values = values || dataValues(ctx, groups, lines)).some(v => v.includes(w));
            const gone = new Set();
            // The matches TTP keeps (in an open record; the void group's
            // always): only those read a line.
            const dataMatches = new Map();
            matches.forEach((es, L) => {
                const d = es.filter(e => e.g !== VOID_GROUP);
                if (d.length) dataMatches.set(L, d);
            });
            const used = new Map();
            // (And the record each line lands in, per group: its lines.)
            const recordOf = new Map(); // L → Map(group → the record's lines)
            const recLines = new Map(); // record → its lines
            simRecords(groups, all, dataMatches, (e, L, rec) => {
                push(used, L, e);
                if (!recLines.has(rec)) recLines.set(rec, new Set());
                recLines.get(rec).add(L);
                if (!recordOf.has(L)) recordOf.set(L, new Map());
                recordOf.get(L).set(e.g, recLines.get(rec));
            });
            matches.forEach((es, L) => es.forEach(e => e.g === VOID_GROUP && push(used, L, e)));
            const keeps = (x, L) => (used.get(L) || []).includes(x);
            const otherReads = (e, L) => (used.get(L) || []).some(x => x.g !== e.g && !gone.has(x));
            // A line that opens its group's records, when the group has
            // other lines or groups in it: leaving it out would leave them
            // with no record to go in.
            const opens = e => {
                const marked = e.g.lines.filter(isStart);
                return (marked.length ? marked.length === 1 && marked[0] === e.tl : e.g.lines[0] === e.tl) && (e.g.lines.length > 1 || e.g.children.length > 0);
            };
            // The line that reads e's lines in its stead, if any: another
            // group's line beside e's group (in the same group, or both top
            // level: a line of another section's record would read them
            // into that record) that keeps every line e reads, takes no line
            // of a third group, owns as many lines as e, collects no list
            // (joinmatches: it would add e's lines to the record before
            // them), and names its values
            // no worse (no more generic names: col3, value_2), or reads only
            // e's lines and can't be left out itself. e then adds only a
            // second record of each line. The one with the best names.
            const ownCount = e => reads.get(e).length - (stolen.get(e) || []).length;
            const parentOf = new Map();
            const walk = (gs, up) => gs.forEach(g => {
                parentOf.set(g, up);
                walk(g.children, g);
            });
            walk(groups, null);
            // (A line of another table of the level's split, splitSiblings,
            // stands in for e only where it reads e's lines alike: every
            // value under e's name, #753 review.)
            const misreads = (x, e, L) => splitSiblings(x.g, e.g) && !sameReading(e.tl, x.tl, L.raw, sameSample(x.g, e.g));
            const readsAlso = e => data.filter(x => x.g !== e.g && !reads.get(e).some(L => misreads(x, e, L)) && !gone.has(x) && reads.has(x) && parentOf.get(x.g) === parentOf.get(e.g) && !x.tl.parts.some(p => p.join) &&
                (stolen.get(x) || []).every(L => ownerOf.get(L) === e.g) && ownCount(x) >= ownCount(e) &&
                reads.get(e).every(L => keeps(x, L)) &&
                // (While copies left out may still pay, #605 review 2: the
                // line kept captures every value e does on e's lines, so
                // "2 D" read as one cell never replaces "2" and "D".)
                (!ctx.restore || reads.get(e).every(L => {
                    const have = new Set(simKeep(x.tl, L.raw) || []);
                    const xs = (recordOf.get(L) || new Map()).get(x.g);
                    const es = (recordOf.get(L) || new Map()).get(e.g) || new Set([L]);
                    // (In a record of its own, as spare's ownRecord.)
                    return (simKeep(e.tl, L.raw) || []).every(v => v === '' || have.has(v)) && !!xs && [...xs].every(M => M === L || es.has(M));
                })) &&
                (genericNames(x.tl) <= genericNames(e.tl) || (opens(x) && reads.get(x).every(L => (matches.get(L) || []).includes(e)))))
                .reduce((a, x) => (!a || genericNames(x.tl) < genericNames(a.tl) ? x : a), null);
            // Data lines first: a void line is left out only when no data
            // line could be fixed instead.
            const order = [...stolen.keys()].sort((a, b) => (a.g === VOID_GROUP) - (b.g === VOID_GROUP));
            for (const e of order) {
                // (A line of a row in doubt, tableGroup's, stays: the
                // double match is what gate 1 must report, #513.)
                if (gone.has(e) || e.tl.doubt) continue;
                const ls = stolen.get(e);
                const theirs = new Set(ls);
                const mine = reads.get(e).filter(L => !theirs.has(L));
                if (e.g === VOID_GROUP) {
                    // A void line holding a value, whose lines data lines read.
                    if (!/\d/.test(e.text) || !reads.get(e).every(L => otherReads(e, L))) continue;
                    ctx.voids.delete(e.text);
                    ctx.voidLines = ctx.voidLines.filter(L => ctx.voidTextOf.get(L) !== e.text);
                    gone.add(e);
                    changed = true;
                    break;
                }
                const own = mine.map(L => simKeep(e.tl, L.raw));
                // Lines of one kind (each word of the same type: "gy3
                // 65201:13 ipv4 Vl13" and "SUBNET100 100:100 ipv4 Gi0/0.100")
                // are one table's rows, however two groups split them: a
                // shape that tells them apart would fit only these values.
                const kinds = new Set(mine.map(lineKind));
                if (!ls.some(L => kinds.has(lineKind(L))) && narrowLine(e.tl, own, ls.map(L => simKeep(e.tl, L.raw)))) {
                    changed = true;
                    continue;
                }
                // Lines with a value (a digit) the void group was given,
                // which e reads where no other data line does, when a
                // literal word anchors e: e's, not ignored. A void line's text goes when every line the
                // void group was given with it is one of them.
                const worded = e.tl.parts.some(p => !isVar(p) && p.lit.split(/[ \t]+/).some(isAnchor));
                const valued = new Set(!worded ? [] : ls.filter(L => voidSet.has(L) && /\d/.test(L.raw) && (matches.get(L) || []).every(x => x === e || x.g === VOID_GROUP)));
                const texts = new Set([...valued].map(L => ctx.voidTextOf.get(L)));
                ctx.voidLines.forEach(L => {
                    if (texts.has(ctx.voidTextOf.get(L)) && !valued.has(L)) texts.delete(ctx.voidTextOf.get(L));
                });
                if (texts.size > 0) {
                    const back = ctx.voidLines.filter(L => texts.has(ctx.voidTextOf.get(L)));
                    texts.forEach(t => ctx.voids.delete(t));
                    ctx.voidLines = ctx.voidLines.filter(L => !texts.has(ctx.voidTextOf.get(L)));
                    e.tl.src = (e.tl.src || []).concat(back);
                    changed = true;
                    break;
                }
                if (ls.every(L => voidSet.has(L)) && excludeVoid(e.tl, own, ls, isValue)) {
                    changed = true;
                    continue;
                }
                const also = mine.length > 0 && readsAlso(e);
                if (!opens(e) && (mine.length === 0 || also)) {
                    e.g.lines = e.g.lines.filter(tl => tl !== e.tl);
                    if (e.g.split) (e.g.split.gone = e.g.split.gone || []).push(e.tl);
                    // The line that reads its lines now owns them, in the
                    // more general form of the two (#592 review).
                    if (also) {
                        also.tl.src = (also.tl.src || []).concat(e.tl.src || []);
                        if (generalCopy(e, also, reads.get(also))) also.tl.parts = e.tl.parts.map(p => Object.assign({}, p, p.exclude ? { exclude: p.exclude.slice() } : {}));
                    }
                    gone.add(e);
                    changed = true;
                    // The others' matches have changed: simulate again.
                    break;
                }
            }
            // Nothing above could fix the lines left (#605): of the lines
            // still matching another group's sample line, one whose every
            // sample line another group's line (or the void group) reads
            // in an open record is a second copy of those lines: it is
            // left out, and no sample line goes unread. Two groups' copies
            // of one table's rows (lineKind) are where this is needed: no
            // shape tells them apart. Of several, the copy that collects
            // a list (joinmatches: a value of one record repeated from
            // another's lines), then one that opens no group's records,
            // then the one that owns the fewest lines, with the most
            // generic names. A line opening a group with child groups and
            // no other line stays: its children would have no record.
            if (!changed && !ctx.noSpares) {
                // (Read by a line that starts a record: a line inside a
                // record may find it closed where the simulation has it
                // open, as by another group's start. The void group keeps
                // no value.)
                const starts = x => x.g !== VOID_GROUP && (isStart(x.tl) || (!x.g.lines.some(isStart) && x.g.lines[0] === x.tl));
                // (And it captures every value the copy does there: a line
                // that reads it as one phrase, or as a word each, keeps the
                // text but not the values.)
                const keepsValues = (x, e, L) => {
                    if (x.g === VOID_GROUP) return false;
                    const have = new Set(simKeep(x.tl, L.raw) || []);
                    return (simKeep(e.tl, L.raw) || []).every(v => v === '' || have.has(v));
                };
                // (Beside the copy, as readsAlso's line is: under the same
                // group, or both top level; or a top-level list's, whose
                // records need no other open. A child group's line under
                // another parent would read the lines into whichever
                // record of that parent is open.)
                // (A top-level list's line keeps a child copy's lines only
                // when the copy's parent opens one record a sample at most,
                // #605 review 2: "Flags: …" over its rows, not aggregator
                // sa1 over its ports and sa2 over its own, whose rows the
                // flat list would cut off from their aggregator.)
                const oneRecord = g => {
                    if (!g) return true;
                    const marked = g.lines.filter(isStart);
                    const st = new Set(marked.length ? marked : g.lines.slice(0, 1));
                    return all.every(sample => sample.filter(L => (matches.get(L) || []).some(x => x.g === g && st.has(x.tl))).length <= 1);
                };
                const beside = (x, e) => parentOf.get(x.g) === parentOf.get(e.g) || (!parentOf.get(x.g) && x.g.list && oneRecord(parentOf.get(e.g)));
                // (And its record at the line holds no other line but those
                // the copy's record there holds, #605 review 3: a record that
                // also takes the next row's line merges two neighbours.)
                const ownRecord = (x, e, L) => {
                    const xs = (recordOf.get(L) || new Map()).get(x.g);
                    const es = (recordOf.get(L) || new Map()).get(e.g) || new Set([L]);
                    return !!xs && [...xs].every(M => M === L || es.has(M));
                };
                const spare = e => e.g !== VOID_GROUP && reads.get(e).every(L => (used.get(L) || []).some(x => x.g !== e.g && !misreads(x, e, L) && beside(x, e) && starts(x) && keepsValues(x, e, L) && ownRecord(x, e, L))) &&
                    !(opens(e) && (e.g.lines.length > 1 || e.g.children.length > 0));
                const rank = e => [e.tl.parts.some(p => p.join) ? 0 : 1, -genericNames(e.tl), opens(e) ? 1 : 0, ownCount(e)];
                const before = (a, b) => {
                    const x = rank(a);
                    const y = rank(b);
                    for (let k = 0; k < x.length; k++) if (x[k] !== y[k]) return x[k] < y[k];
                    return false;
                };
                const drop = [...stolen.keys()].filter(e => !e.tl.doubt && spare(e)).reduce((a, e) => (!a || before(e, a) ? e : a), null);
                if (drop) {
                    // (selfCheck goes back to the lines as they were before
                    // the first copy left out when the double matches can't
                    // all go: then it, and the rounds after it, only lost
                    // data.)
                    if (!ctx.restore) {
                        ctx.restore = snapshotOf(ctx, groups);
                        ctx.readBefore = new Set(readersOf(ctx, groups, all).keys());
                        ctx.spareLimit = budget ? budget.steps + (budget.limit - budget.steps) / 2 : Infinity;
                    }
                    drop.g.lines = drop.g.lines.filter(tl => tl !== drop.tl);
                    if (drop.g.split) (drop.g.split.gone = drop.g.split.gone || []).push(drop.tl);
                    changed = true;
                }
            }
            if (!changed) return;
        }
    }

    /**
     * charShape is the class of the characters vals' words are made of,
     * repeated ("23" and "----" are [\d-]+, "ssh" and "ftp-client"
     * [a-z-]+), or null when that takes any word of letters and digits
     * with no other character, or a "|" or quote (which a re() can't hold).
     */
    function charShape(vals) {
        const chars = new Set(vals.join(''));
        if (chars.size === 0 || chars.has('|') || chars.has('"') || chars.has("'") || [...chars].some(c => /\s/.test(c))) return null;
        let cls = '';
        if ([...chars].some(c => /\d/.test(c))) cls += '\\d';
        if ([...chars].some(c => /[a-z]/.test(c))) cls += 'a-z';
        if ([...chars].some(c => /[A-Z]/.test(c))) cls += 'A-Z';
        const other = [...chars].filter(c => !/[A-Za-z0-9]/.test(c));
        if (other.length === 0 && cls === '\\da-zA-Z') return null;
        other.sort().forEach(c => (cls += c === '-' ? '' : c.replace(/[[\]\\^]/g, '\\$&')));
        if (chars.has('-')) cls += '-';
        return `[${cls}]+`;
    }

    /**
     * keyAnchored: tl is a key=value line (eqGroup) with a literal key=
     * word glued to a capture (#984). The key= word is layout, not cell
     * text: the line reads only rows with that key there, so its rows are
     * rows when they hold no digit ("type=yes disabled=yes"), not void
     * lines.
     */
    function keyAnchored(tl) {
        return !kvOff && tl.parts.some(p => isVar(p) && p.prefix && !p.keyName && EQ_KEY.test(p.prefix));
    }

    /**
     * looseLine: no capture of tl is typed (each is a word, words, or a
     * re() of any words: untypedPart) and no literal word anchors it: it
     * matches any line of its word count (#521).
     */
    function looseLine(tl) {
        const vars = tl.parts.filter(isVar);
        return vars.length > 0 && vars.every(untypedPart) && !tl.parts.some(p => !isVar(p) && p.lit.split(/[ \t]+/).some(isAnchor));
    }

    /**
     * anchorLoose anchors each line still loose (looseLine) after
     * anchorLines (#521), though it matches no other group's sample line:
     * a new sample's line of its word count would be read as its record.
     * - Typed: each capture that reads one word on every line it reads
     *   takes the widest strong shape those words fit (strongShapes), else
     *   the class of their characters (charShape).
     * - Else, when the lines it reads hold no digit, it is left out and
     *   the lines no other line reads go to the void group: they carry no
     *   value.
     * - Else it is kept as it is (its lines hold values, and no shape
     *   types them).
     * It returns whether it changed a line, so anchorLines checks again.
     */
    function anchorLoose(ctx, groups, all) {
        if (!dataEntries(groups).some(e => looseLine(e.tl))) return false;
        let changed = false;
        const lines = all.flat().filter(L => L.kind !== 'blank');
        const entries = dataEntries(groups);
        const matches = matchMap(entries, lines);
        entries.filter(e => looseLine(e.tl)).forEach(e => {
            const read = lines.filter(L => (matches.get(L) || []).includes(e));
            if (read.length === 0) return;
            const caps = read.map(L => simKeep(e.tl, L.raw));
            let typed = false;
            e.tl.parts.filter(isVar).forEach((p, i) => {
                if (p.opt || p.rest || p.prefix || p.suffix || p.span) return;
                const vals = caps.map(c => c[i]);
                if (vals.some(v => !v || / /.test(v))) return;
                const sh = strongShapes(vals);
                const re = sh.length ? sh[sh.length - 1] : charShape(vals);
                if (!re) return;
                p.type = 're';
                p.re = re;
                delete p.words;
                typed = true;
                changed = true;
            });
            if (typed || read.some(L => /\d/.test(L.raw))) return;
            // (Nor a key=value line, keyAnchored, #984: its rows are rows.)
            if (keyAnchored(e.tl)) return;
            const marked = e.g.lines.filter(isStart);
            const opens = (marked.length ? marked.includes(e.tl) : e.g.lines[0] === e.tl) && (e.g.lines.length > 1 || e.g.children.length > 0);
            if (opens) return;
            read.filter(L => (matches.get(L) || []).every(x => x === e)).forEach(L => addVoid(ctx, L, false));
            e.g.lines = e.g.lines.filter(tl => tl !== e.tl);
            changed = true;
        });
        return changed;
    }

    /**
     * simRecords simulates TTP's records over every sample: a group's
     * record opens where a start line of it matches (its first line when
     * none is marked), when the group is top-level or a record of the group
     * around it is open, and closes at its next start or a start of a group
     * around it. used(e, L, record) is called for each match that lands in
     * an open record (TTP drops the others), the record being a Map the
     * caller may fill. Returns each group's start lines.
     */
    function simRecords(groups, all, matches, used) {
        const starts = new Map();
        const kids = new Map();
        const parent = new Map();
        const walk = (gs, up) => gs.forEach(g => {
            const marked = g.lines.filter(isStart);
            starts.set(g, new Set(marked.length ? marked : g.lines.slice(0, 1)));
            kids.set(g, g.children);
            parent.set(g, up);
            walk(g.children, g);
        });
        walk(groups, null);
        all.forEach(sample => {
            const records = new Map(); // group → its open record
            const close = g => kids.get(g).forEach(k => {
                records.delete(k);
                close(k);
            });
            sample.forEach(L => {
                const es = matches.get(L);
                if (!es) return;
                es.filter(e => starts.get(e.g).has(e.tl) && (!parent.get(e.g) || records.has(parent.get(e.g)))).forEach(e => {
                    records.set(e.g, new Map());
                    close(e.g);
                });
                es.forEach(e => {
                    if (records.has(e.g)) used(e, L, records.get(e.g));
                });
            });
        });
        return starts;
    }

    /**
     * undoTails gives the captures optionalTail renamed their own names
     * back (#557 P3) when a simulated record holds both lines of the pair:
     * the shared names would join two rows' values into lists.
     */
    function undoTails(groups, all) {
        const marked = [];
        const walk = gs => gs.forEach(g => {
            g.lines.forEach(tl => tl.parts.forEach(p => {
                if (p.tailId) marked.push(p);
            }));
            walk(g.children);
        });
        walk(groups);
        if (marked.length === 0) return;
        const ids = p => (p.tailId ? [p.tailId] : []).concat(p.tailIds || []);
        const clash = new Set();
        const matches = matchMap(dataEntries(groups), all.flat().filter(L => L.kind !== 'blank'));
        simRecords(groups, all, matches, (e, L, rec) => {
            e.tl.parts.filter(isVar).forEach(p => ids(p).forEach(id => {
                const k = `tail\u0000${id}`;
                if (!rec.has(k)) rec.set(k, new Set());
                rec.get(k).add(e.tl);
                if (rec.get(k).size > 1) clash.add(id);
            }));
        });
        marked.forEach(p => {
            // (Unless a later pass renamed it.)
            if (clash.has(p.tailId) && p.name === p.tailName) p.name = p.tailOf;
        });
    }

    /**
     * markRepeats finds, by simulating TTP's records, a variable that a
     * group's record would get twice: a line that repeats inside one record
     * (several "via" lines under one route), or two lines sharing a name.
     * TTP keeps the first value and drops the rest (gate 1's dropped-match).
     * Such a variable collects every value in a list (joinmatches |
     * to_list, #522); on the lines other than the start line, when the
     * start line holds the name too, it takes a name of its own. A record starts where a
     * start line of its group matches (the first line when none is marked)
     * and ends at the next one, or at a start of a group around it.
     */
    function markRepeats(groups, all) {
        const entries = dataEntries(groups);
        const matches = matchMap(entries, all.flat().filter(L => L.kind !== 'blank'));
        const repeated = new Map();
        const starts = simRecords(groups, all, matches, (e, L, rec) => {
            e.tl.parts.filter(isVar).forEach(p => {
                rec.set(p.name, (rec.get(p.name) || 0) + 1);
                if (rec.get(p.name) > 1) {
                    if (!repeated.has(e.g)) repeated.set(e.g, new Set());
                    repeated.get(e.g).add(p.name);
                }
            });
        });
        repeated.forEach((names, g) => {
            // When at least half the group's values past its start line
            // repeat (six or more), a record is missing its start line, not
            // repeating a line (review 2 of #518): lists would merge two
            // records' values into one. Gate 1 fails on the dropped match.
            // Lists are lossless, though, when one line repeats: each list
            // holds its values in step (#601). Sub-blocks that repeat in
            // step under the start line are no exception: a record whose
            // start line is missing (or not matched) looks just the same,
            // and its values would join the record before it (review 1 of
            // #602).
            const restLines = g.lines.filter(tl => !starts.get(g).has(tl));
            const rest = new Set(restLines.flatMap(tl => tl.parts.filter(isVar).map(p => p.name)));
            if (rest.size >= 6 && names.size * 2 >= rest.size) {
                const again = restLines.filter(tl => tl.parts.some(p => isVar(p) && names.has(p.name)));
                if (again.length !== 1) return;
            }
            const onStart = new Set([...starts.get(g)].flatMap(tl => tl.parts.filter(isVar).map(p => p.name)));
            // A name the start line holds too gets a name of its own on the
            // other lines, so the start's value stays a single value.
            const renamed = new Map();
            g.lines.filter(tl => !starts.get(g).has(tl)).forEach(tl => tl.parts.forEach(p => {
                if (!isVar(p) || !names.has(p.name)) return;
                if (onStart.has(p.name)) {
                    if (!renamed.has(p.name)) renamed.set(p.name, uniqueName(g, `${p.name}_more`));
                    p.name = renamed.get(p.name);
                }
                p.join = true;
            }));
            // A line that repeats repeats all its values: each of them is
            // a list.
            g.lines.filter(tl => !starts.get(g).has(tl) && tl.parts.some(p => p.join)).forEach(tl => tl.parts.forEach(p => {
                if (isVar(p) && !onStart.has(p.name)) p.join = true;
            }));
        });
    }

    /**
     * selfCheck checks the template the heuristic built against every
     * sample line by simulation and repairs what gate 1 would fail by
     * construction: lines of two groups matching one sample line (#521),
     * values a record gets twice, exclude() on a header a data line would
     * match, and exclude() outside the allowlist (#522).
     */
    function selfCheck(ctx, groups, all) {
        const lines = all.flat().filter(L => L.kind !== 'blank');
        resolveDoubles(groups, all);
        // Lines narrowing left untyped (#530); the lines that rebuilds are
        // narrowed in turn.
        if (guardUntyped(ctx, groups, all)) resolveDoubles(groups, all);
        undoTails(groups, all);
        markRepeats(groups, all);
        placeExcludes(ctx, groups, lines);
        checkExcludes(ctx, groups, lines);
        // The lines as they now stand, against every sample line (#521).
        // A line anchorLoose leaves out gives its lines to the void group:
        // the check runs again on what it changed (#592 review).
        for (let round = 0; round < 3; round++) {
            anchorLines(ctx, groups, all);
            if (!anchorLoose(ctx, groups, all)) break;
        }
        checkExcludes(ctx, groups, lines);
        // Copies anchorLines left out (#605) pay only when no sample line is
        // read by lines of two groups any more, and every line read before
        // the first went is read still (a row whose start line went loses
        // its record): else the lines go back to what they were before the
        // first.
        if (ctx.restore) {
            const read = readersOf(ctx, groups, all);
            if ([...read.values()].some(gs => gs.size > 1) || [...ctx.readBefore].some(L => !read.has(L))) ctx.restore();
        }
        ctx.restore = null;
        ctx.readBefore = null;
    }

    // A leading zero (#991): a value of two digits or more starting with
    // 0 (a lone 0 is none), signed or not.
    const LEADING_ZERO = /^-?0\d/;
    // (Where a line can hold one.)
    const ZERO_DIGIT = /0\d/;

    /**
     * keepZeros marks as text (p.zeros: renderLine writes its pattern with
     * no to_int) every integer capture of a field, in a group, of which a
     * capture of that group reads a sample value with a leading zero
     * (#991, owner decision 2026-12-19): to_int would drop the zeros
     * (`0800` as 800). Only the conversion goes; the pattern, and so what
     * the line matches, stays. Which sample lines a template line reads
     * is simulated as selfCheck's checks are (simKeep), over the sample
     * lines that hold a 0 before a digit (zeroIndex), with a budget of
     * its own; past it, only the lines each template line was built from
     * (tl.src). An unseen value with a leading zero, in a column whose
     * sample values have none, still loses its zeros (a known limit).
     */
    function keepZeros(groups, all) {
        const typed = [];
        const walk = gs => gs.forEach(g => {
            g.lines.forEach(tl => {
                if (tl.parts.some(p => isVar(p) && !p.opt && (p.type === 'int' || p.type === 'sint'))) typed.push({ g, tl });
            });
            walk(g.children || []);
        });
        walk(groups);
        if (!typed.length) return;
        const marked = new Map(); // group → Set(field name)
        const look = (e, caps) => {
            if (!caps) return;
            e.tl.parts.filter(isVar).forEach((p, i) => {
                if ((p.type === 'int' || p.type === 'sint') && !p.opt && typeof caps[i] === 'string' && LEADING_ZERO.test(caps[i])) {
                    if (!marked.has(e.g)) marked.set(e.g, new Set());
                    marked.get(e.g).add(p.name);
                }
            });
        };
        const outer = budget;
        budget = { steps: 0, limit: SIM_BUDGET, cache: new Map(), out: false };
        try {
            // (Only a line holding "0" before a digit can give a capture
            // with a leading zero: the others are not read.)
            const lines = (all || []).flat().filter(L => L.kind !== 'blank' && L.raw !== undefined && ZERO_DIGIT.test(L.raw));
            const index = zeroIndex(typed);
            lines.forEach(L => index.candidates(L).forEach(e => look(e, simKeep(e.tl, L.raw))));
        } catch (err) {
            if (!(err instanceof BudgetExceeded)) throw err;
            marked.clear();
            budget = null;
            typed.forEach(e => (e.tl.src || []).forEach(L => L && L.raw !== undefined && ZERO_DIGIT.test(L.raw) && look(e, simKeep(e.tl, L.raw))));
        } finally {
            budget = outer;
        }
        marked.forEach((names, g) => g.lines.forEach(tl => tl.parts.forEach(p => {
            if (isVar(p) && names.has(p.name) && (p.type === 'int' || p.type === 'sint')) p.zeros = true;
        })));
    }

    /**
     * zeroIndex is matchIndex for keepZeros, sharper on a line of one word
     * per part: it is tried only on a sample line with its indent, its
     * word count and each of its literal words in place, as simMatch
     * needs for it to match (a line of many template lines that differ
     * in a word after the first, #991 review: matchIndex tries them all
     * on each such sample line), and with a 0 before a digit in a word
     * one of its integer captures takes (a capture is part of its word,
     * so a word without one gives no leading zero). Any other line is
     * matchIndex's.
     */
    function zeroIndex(entries) {
        const intPart = p => !p.opt && (p.type === 'int' || p.type === 'sint');
        const fixedBy = new Map(); // indent|words → Map(literal positions → {pos, by: Map(words → [{e, ints}])})
        const rest = [];
        entries.forEach(e => {
            const { parts, fixed } = simParts(e.tl);
            if (e.tl.pipe || parts.length === 0 || fixed < parts.length) {
                rest.push(e);
                return;
            }
            const pos = [];
            parts.forEach((p, i) => p.lit !== undefined && pos.push(i));
            const k = e.tl.indent + '\u0000' + parts.length;
            if (!fixedBy.has(k)) fixedBy.set(k, new Map());
            const shapes = fixedBy.get(k);
            const pk = pos.join(',');
            if (!shapes.has(pk)) shapes.set(pk, { pos, by: new Map() });
            const by = shapes.get(pk).by;
            const wk = pos.map(i => parts[i].lit).join('\u0000');
            if (!by.has(wk)) by.set(wk, []);
            const ints = [];
            parts.forEach((p, i) => (p.compound ? p.compound.some(intPart) : p.lit === undefined && intPart(p)) && ints.push(i));
            by.get(wk).push({ e, ints });
        });
        const others = matchIndex(rest);
        return {
            candidates(L) {
                const s = simLine(L.raw);
                const at = others.candidates(L);
                const shapes = fixedBy.get(s.indent + '\u0000' + s.toks.length);
                if (shapes) shapes.forEach(({ pos, by }) => (by.get(pos.map(i => s.toks[i].text).join('\u0000')) || []).forEach(x => {
                    if (x.ints.some(i => ZERO_DIGIT.test(s.toks[i].text))) at.push(x.e);
                }));
                return at;
            },
        };
    }

    /**
     * snapshotOf saves groups' lines (copies of them: anchorLines changes
     * their parts in place) and ctx's void lines, and returns a function
     * that puts them back.
     */
    function snapshotOf(ctx, groups) {
        const copy = tl => Object.assign({}, tl, {
            parts: tl.parts.map(p => Object.assign({}, p, p.exclude ? { exclude: p.exclude.slice() } : {}, p.words ? { words: p.words.slice() } : {})),
            src: tl.src && tl.src.slice(),
        });
        const saved = [];
        const walk = gs => gs.forEach(g => {
            saved.push({ g, lines: g.lines.map(copy), children: g.children.slice() });
            walk(g.children);
        });
        walk(groups);
        const top = groups.slice();
        const voids = new Map(ctx.voids);
        const voidLines = ctx.voidLines.slice();
        const voidTextOf = ctx.voidTextOf && new Map(ctx.voidTextOf);
        return () => {
            saved.forEach(x => {
                x.g.lines = x.lines;
                x.g.children = x.children;
            });
            groups.splice(0, groups.length, ...top);
            ctx.voids = voids;
            ctx.voidLines = voidLines;
            ctx.voidTextOf = voidTextOf;
        };
    }

    /**
     * readersOf is, for each sample line some line reads, the groups whose
     * lines read it (the void group's too), as anchorLines simulates it:
     * the data matches TTP keeps (in an open record, simRecords) and the
     * void group's.
     */
    function readersOf(ctx, groups, all) {
        const lines = all.flat().filter(L => L.kind !== 'blank');
        const voids = voidEntries(ctx);
        const matches = matchMap(dataEntries(groups).concat(voids), lines);
        const data = new Map();
        matches.forEach((es, L) => {
            const d = es.filter(e => e.g !== VOID_GROUP);
            if (d.length) data.set(L, d);
        });
        const read = new Map();
        const add = (L, g) => (read.has(L) ? read.get(L).add(g) : read.set(L, new Set([g])));
        simRecords(groups, all, data, (e, L) => add(L, e.g));
        matches.forEach((es, L) => es.forEach(e => e.g === VOID_GROUP && add(L, VOID_GROUP)));
        return read;
    }

    // TTP_FUNCTION_NAMES are the names Python TTP reads as a function or an
    // indicator when a match variable has them (#780): TTP 0.10.1's
    // _variable_class.extract_functions (ttp.py:2121) runs the function a
    // variable's name denotes, so "{{ default }}" is "{{ default |
    // default() }}" and "{{ chain }}" fails to load.
    const TTP_FUNCTION_NAMES = new Set(['chain', 'set', 'default', 'joinmatches', 're', 'contains_re', 'startswith_re', 'endswith_re',
        'notstartswith_re', 'notendswith_re', 'exclude_re', 'exclude', 'contains', 'equal', 'notequal', 'sformat', 'columns',
        'ignore', '_start_', '_end_', '_line_', '_exact_', '_exact_space_', '_headers_']);

    /**
     * renameFunctionNames gives each match variable named in
     * TTP_FUNCTION_NAMES the name with a "_value" suffix (its "_" ends
     * dropped: "_start_" → "start_value"), or that with a "_<k>" suffix
     * when its group has the name already (#780). Every variable of one
     * name in a group gets the same new name.
     */
    function renameFunctionNames(groups) {
        const walk = g => {
            const vars = g.lines.flatMap(tl => tl.parts.filter(isVar));
            const used = new Set([...(g.names || []), ...vars.flatMap(p => [p.name, p.keyName].filter(Boolean))]);
            // One new name per old name: a variable on several of the
            // group's lines (its line variants) keeps one name.
            const renamed = new Map();
            const fix = n => {
                if (!renamed.has(n)) renamed.set(n, freeName(used, `${n.replace(/^_+|_+$/g, '')}_value`));
                return renamed.get(n);
            };
            vars.forEach(p => {
                if (TTP_FUNCTION_NAMES.has(p.name)) p.name = fix(p.name);
                if (p.keyName && TTP_FUNCTION_NAMES.has(p.keyName)) p.keyName = fix(p.keyName);
            });
            g.children.forEach(walk);
        };
        groups.forEach(walk);
    }

    /**
     * renameChildren gives a child group a name none of its parent's own
     * variables has (#530). TTP puts a child's records under its name in
     * the parent's record, so a child named like a parent variable ("name"
     * under a group that captures name) loses every record to the
     * variable's value: gate 1's dropped-match.
     */
    function renameChildren(ctx, groups) {
        const walk = g => {
            const own = new Set(g.lines.flatMap(tl => tl.parts.filter(isVar).flatMap(p => [p.name, p.keyName].filter(Boolean))));
            g.children.forEach(c => {
                if (own.has(c.name)) {
                    // The plural of its name, less a "_2" suffix
                    // ("interference_2" → "interferences"), else that
                    // with a suffix of its own.
                    const base = pluralName(c.name.replace(/_\d+$/, ''));
                    c.name = freeName(ctx.groupNames, base);
                    while (own.has(c.name)) c.name = freeName(ctx.groupNames, base);
                }
                walk(c);
            });
        };
        groups.forEach(walk);
    }

    // ------------------------------------------- legend lookups (#561)

    // The name of the <vars> regex of an optional MAC (renderLine).
    const OPT_MAC = 'OPT_MAC';

    /**
     * LEGEND_ENTRY finds where a legend entry starts, as gate 1 reads it
     * (parser/gate1_v4.go legendEntryRe, the same regex): at the line's
     * start (after blanks and perhaps a "Label:" of words), after "," or
     * ";", or after two or more blanks; then KEY, one word (Go's \S, ASCII
     * whitespace); blanks, "-", blanks.
     */
    const LEGEND_ENTRY = /(?:^[ \t]*(?:[A-Za-z][A-Za-z0-9 _]*:[ \t]+)?|[,;][ \t]*|[ \t]{2,})([^\t\n\f\r ]+)[ \t]+-[ \t]+/g;

    /**
     * legendPairs reads a legend line's "KEY - meaning" entries (show ip
     * route's "Codes: L - local, C - connected") by gate 1's rule
     * (legendEntries in parser/gate1_v4.go): a meaning runs to where the
     * next entry starts, or to the line's end, less the blanks, commas
     * and semicolons it ends with. So it ends where the legend's entry
     * ends: "N - not in use, no aggregation" is one entry.
     */
    function legendPairs(raw) {
        const line = raw.replace(/[ \t\r]+$/, '');
        const ms = [];
        const re = new RegExp(LEGEND_ENTRY.source, 'g');
        let m;
        while ((m = re.exec(line))) ms.push({ start: m.index, end: m.index + m[0].length, key: m[1] });
        const out = [];
        ms.forEach((x, i) => {
            const to = i + 1 < ms.length ? ms[i + 1].start : line.length;
            const meaning = line.slice(x.end, to).replace(/[ \t,;]+$/, '');
            if (meaning) out.push({ key: x.key, meaning });
        });
        return out;
    }

    /**
     * SWALLOWED_ENTRY finds, in a meaning, what reads as the legend's next
     * entry: a "," or ";", or two or more blanks, then one or two words,
     * blanks, "-", blanks ("BGP, B I - iBGP"; "local  S E - static"). Gate 1
     * refuses a meaning holding it or a tab (parser/gate1_v4.go
     * swallowedEntryRe, the same regex; #570 reviews 2 and 3).
     */
    const SWALLOWED_ENTRY = /(?:[,;][ \t]*|[ \t]{2,})[^\t\n\f\r ,;]+(?:[ \t]+[^\t\n\f\r ,;]+)?[ \t]+-[ \t]+/;

    // TWO_WORD_KEY: a legend entry with a key of two words ("B I - iBGP"),
    // where LEGEND_ENTRY starts one; group 1 is the first word.
    const TWO_WORD_KEY = /(?:^[ \t]*|[,;][ \t]*|[ \t]{2,})([^\t\n\f\r ,;:]+)[ \t]+[^\t\n\f\r ,;:-][^\t\n\f\r ,;:]*[ \t]+-[ \t]+/;

    /** swallowsEntry: gate 1 refuses meaning as one entry's text. */
    const swallowsEntry = meaning => meaning.includes('\t') || SWALLOWED_ENTRY.test(meaning);

    // LEGEND_START: a line that starts with a legend entry, after blanks and
    // perhaps a "Label:" of words (LEGEND_ENTRY's first branch).
    const LEGEND_START = /^[ \t]*(?:[A-Za-z][A-Za-z0-9 _]*:[ \t]+)?[^\t\n\f\r ]+[ \t]+-[ \t]+/;

    // LEGEND_LEAD: a line led by words (group 1) up to its first "," or
    // ";", which an entry follows (legendEntryCount).
    const LEGEND_LEAD = /^([ \t]*[A-Za-z][^\t,;]*)[,;][ \t]*[^\t\n\f\r ]+[ \t]+-[ \t]+/;

    /**
     * legendEntryCount is how many legend entries a line is made of (#576),
     * or 0 when it isn't made of them: it starts with an entry, and every
     * entry's meaning starts with a letter or "(" and holds no two blanks
     * in a row. So a table row with "-" cells ("1500  -  -  0", "Full  -
     * DIS  10000") is none: its "meanings" are "-", digits, or run on
     * over further columns.
     */
    function legendEntryCount(raw) {
        const line = raw.replace(/[ \t\r]+$/, '');
        // Or a lead of words with no two blanks in a row, then entries
        // after a "," or ";", two or more: show ethernet-switching table's
        // "MAC flags (S - static MAC, D - dynamic MAC, ..." (#576 review).
        const lead = !LEGEND_START.test(line) && LEGEND_LEAD.exec(line);
        if (!LEGEND_START.test(line) && !(lead && !/[ \t]{2}/.test(lead[1].trim()))) return 0;
        const pairs = legendPairs(line);
        if (lead && pairs.length < 2) return 0;
        return pairs.every(p => /^[A-Za-z(]/.test(p.meaning) && !/[ \t]{2}/.test(p.meaning)) ? pairs.length : 0;
    }

    // LEGEND_LABEL: a line's "Label:" of words, as LEGEND_START reads one.
    const LEGEND_LABEL = /^[ \t]*([A-Za-z][A-Za-z0-9 _]*?)[ \t]*:[ \t]+/;

    /**
     * varyingLegendLabels is the labels of lines made of legend entries
     * where one key has two meanings, in any of the samples (#576 review):
     * "Auth Precedence : mac-auth - Authenticated, dot1x - Not attempted"
     * and, elsewhere, "... dot1x - Authenticated, mac-auth - Not attempted"
     * are the values of a label: value line, not a legend. Case aside,
     * and where one meaning starts the other.
     */
    function varyingLegendLabels(all) {
        const seen = new Map(); // label -> Map(key -> meaning)
        const out = new Set();
        all.forEach(lines => lines.forEach(L => {
            if (L.kind === 'blank' || L.kind === 'sep') return;
            const label = LEGEND_LABEL.exec(L.raw);
            if (!label || legendEntryCount(L.raw) === 0) return;
            if (!seen.has(label[1])) seen.set(label[1], new Map());
            const m = seen.get(label[1]);
            legendPairs(L.raw).forEach(p => {
                // Case aside ("X - disabled" here, "X - DISABLED" there is
                // one legend: mikrotik ip address print), and a meaning
                // that runs on over an entry the line misspells ("Trans
                // Bridge, B- Source Route Bridge" for "Trans Bridge": show
                // cdp neighbors) is the same one.
                const meaning = p.meaning.toLowerCase();
                const prior = m.get(p.key);
                if (prior !== undefined && !prior.startsWith(meaning) && !meaning.startsWith(prior)) out.add(label[1]);
                if (prior === undefined || meaning.length < prior.length) m.set(p.key, meaning);
            });
        }));
        return out;
    }

    /**
     * paddedAlone: line i, a run of legend entries by itself, is a labelled
     * line whose neighbours (no blank line between) are label : value
     * lines, one of them padded ("    Status          : mac-auth
     * Authenticated" over "    Auth Precedence : mac-auth - ..."): a
     * label: value line, not a legend (#576 review).
     */
    function paddedAlone(lines, i) {
        if (!LEGEND_LABEL.test(lines[i].raw)) return false;
        const next = [lines[i - 1], lines[i + 1]].filter(L => L && L.kind !== 'blank');
        const kvs = next.map(L => pkvOf(L.raw));
        return next.length > 0 && kvs.every(Boolean) && kvs.some(p => p.pad >= 2) && next.every(L => legendEntryCount(L.raw) === 0);
    }

    /** isLegendLine: a line of two or more legend entries (#576). */
    const isLegendLine = raw => legendEntryCount(raw) >= 2;

    /**
     * markLegends marks a sample's legend lines (L.legend, kind text, #576):
     * each run of lines (no blank line between) made of legend entries
     * that holds a line of two or more (isLegendLine), and so each line of
     * one entry in it ("H - Hot-standby (LACP only)" under "I - stand-alone
     * s - suspended"); and a run of one-entry lines after a legend past
     * blank lines only (show etherchannel summary's "M - not in use, ...",
     * "u - unsuitable for bundling"). Not a line by itself among padded
     * label : value lines (paddedAlone), nor a line whose label is in
     * varying (varyingLegendLabels). A legend line is never data:
     * structure() leaves it to the void group, and legendTables may read it.
     */
    function markLegends(lines, varying = new Set()) {
        const counts = lines.map(L => {
            if (L.kind === 'blank' || L.kind === 'sep') return 0;
            const label = LEGEND_LABEL.exec(L.raw);
            return label && varying.has(label[1]) ? 0 : legendEntryCount(L.raw);
        });
        let i = 0;
        let after = false; // only blank lines since a legend run
        while (i < lines.length) {
            if (counts[i] === 0) {
                if (lines[i].kind !== 'blank') after = false;
                i++;
                continue;
            }
            let j = i;
            while (j < lines.length && counts[j] > 0) j++;
            const legend = (after || counts.slice(i, j).some(n => n >= 2)) && !(j === i + 1 && paddedAlone(lines, i));
            if (legend) {
                for (let k = i; k < j; k++) {
                    const L = lines[k];
                    L.legend = true;
                    L.kind = 'text';
                    delete L.kv;
                    delete L.pairs;
                    delete L.eq;
                }
            }
            after = legend;
            i = j;
        }
    }

    /**
     * legendTables builds a lookup table from each legend the template's
     * void group ignores: lines with two or more "KEY - meaning" pairs that
     * no data line matches. A legend is a labelled line ("Codes: ...", the
     * table named after the label: codes) and the unlabelled lines right
     * after it, in one sample; legends of one label merge. A key with two
     * meanings is left out of its table, and so is a pair whose meaning
     * holds what reads as the next entry (swallowsEntry): gate 1 refuses
     * it, and cutting it short would give a pair the legend doesn't hold
     * as an entry. A key with two meanings on any ignored line is left
     * out too. Returns [{name, pairs: Map, lines, twoWord}], lines the
     * legend lines that hold a pair of the table, twoWord the first words
     * of the two-word keys on any ignored line.
     */
    function legendTables(ctx, all) {
        const voided = new Set(ctx.voidLines.filter(L => ctx.voidTextOf && ctx.voids.has(ctx.voidTextOf.get(L))));
        const data = matchMap(dataEntries(ctx.groups), [...voided]);
        const byName = new Map();
        const conflict = new Map();
        const from = new Map(); // name -> the legend lines read into it
        // Every meaning each key has on any ignored line no data line
        // reads, also a line of one entry that is no legend, and on any
        // labelled line, also a data line ("Status codes: s suppressed,
        // ..., i - internal" over "Origin codes: i - IGP"): a key with two
        // is left out of every table (#576 review).
        const meanings = new Map();
        const addMeaning = p => {
            if (swallowsEntry(p.meaning)) return;
            if (!meanings.has(p.key)) meanings.set(p.key, new Set());
            meanings.get(p.key).add(p.meaning);
        };
        // The first words of the two-word keys on those lines ("B I -
        // iBGP", "B E - eBGP"; #576 review): a column holding one reads no
        // table.
        const twoWord = new Set();
        all.forEach(lines => lines.forEach(L => {
            if (L.kind !== 'blank' && LEGEND_LABEL.test(L.raw)) {
                legendPairs(L.raw).filter(p => /^[A-Za-z(]/.test(p.meaning)).forEach(addMeaning);
            }
            if (!voided.has(L) || data.has(L)) return;
            const re = new RegExp(TWO_WORD_KEY.source, 'g');
            let m;
            while ((m = re.exec(L.raw))) {
                twoWord.add(m[1]);
                re.lastIndex = m.index + m[0].length;
            }
            legendPairs(L.raw).forEach(addMeaning);
        }));
        all.forEach(lines => {
            let name = null;
            let last = -2;
            lines.forEach(L => {
                if (!voided.has(L) || data.has(L)) return;
                const pairs = legendPairs(L.raw);
                if (pairs.length < 2 && !(L.legend && pairs.length === 1)) return;
                const label = /^\s*([A-Za-z][A-Za-z ]*?)\s*:\s/.exec(L.raw);
                // A one-letter label ("Q:") names no table (#570 review).
                if (label && !pairs.some(p => p.key.startsWith(label[1]))) name = snake(label[1]).length > 1 ? snake(label[1]) : 'legend';
                else if (L.index !== last + 1 || !name) name = 'legend';
                last = L.index;
                if (!byName.has(name)) {
                    byName.set(name, new Map());
                    conflict.set(name, new Set());
                    from.set(name, []);
                }
                from.get(name).push(L);
                const t = byName.get(name);
                pairs.forEach(p => {
                    if (swallowsEntry(p.meaning)) return;
                    if (t.has(p.key) && t.get(p.key) !== p.meaning) conflict.get(name).add(p.key);
                    else t.set(p.key, p.meaning);
                });
            });
        });
        const out = [];
        byName.forEach((t, name) => {
            conflict.get(name).forEach(k => t.delete(k));
            [...t.keys()].forEach(k => {
                if (meanings.has(k) && meanings.get(k).size > 1) t.delete(k);
            });
            // The legend lines holding a pair the table keeps (#562).
            const lines = from.get(name).filter(L => legendPairs(L.raw).some(p => t.get(p.key) === p.meaning));
            if (t.size > 0 && /^[a-z_][a-z0-9_]*$/.test(name)) out.push({ name, pairs: t, lines, twoWord });
        });
        return out;
    }

    /**
     * addLookups (#561): each one-word capture whose every value in the
     * samples is a key of one legend table reads it, with
     * lookup("<table>", add_field="<capture>_meaning"): the code stays as
     * the sample has it and its meaning is added beside it. A capture whose
     * every value is "-" gets none. Returns the tables some capture reads,
     * so no table is built that no capture reads.
     */
    function addLookups(ctx, groups, all) {
        ctx.groups = groups;
        const tables = legendTables(ctx, all);
        if (tables.length === 0) return [];
        const lines = all.flat().filter(L => L.kind !== 'blank');
        const values = new Map(); // tl -> [[values of var k]]
        matchMap(dataEntries(groups), lines).forEach((es, L) => {
            es.forEach(e => {
                const caps = simMatch(e.tl, L.raw);
                if (!caps) return;
                if (!values.has(e.tl)) values.set(e.tl, []);
                const vs = values.get(e.tl);
                caps.forEach((v, k) => (vs[k] = vs[k] || []).push(v));
            });
        });
        const used = new Set();
        const walk = gs => gs.forEach(g => {
            const names = new Set();
            const lineVars = tl => tl.parts.filter(isVar);
            g.lines.forEach(tl => lineVars(tl).forEach(p => names.add(p.name)));
            // A child group's results key is one of the record's too
            // (gate 1 refuses add_field naming either, #570 review).
            g.children.forEach(c => names.add(c.name));
            g.lines.forEach(tl => {
                const vs = values.get(tl);
                if (!vs) return;
                lineVars(tl).forEach((p, k) => {
                    if (p.opt || p.join || p.rest || multiWord(p.type) || p.lookup || !vs[k] || p.name.startsWith('_')) return;
                    // A column of "-" is a legend's own dashes (show
                    // port-channel summary read as data), not codes, even
                    // where "-" is a key ("- - Out-of-Sync"; #570 review 2).
                    if (vs[k].every(v => v === '-')) return;
                    // Nor where a value starts a two-word key: "B" in
                    // "B E" rows is no "B - Other BGP Routes" (#576 review).
                    // A code column's code (#605) reads the legend its keys
                    // come from, though a code of two keys ("O IA", "S*")
                    // is no key of it: lookup() passes such a value through.
                    const t = p.code ? tables.find(x => vs[k].some(v => [...x.pairs.keys()].some(key => v.split(/ +/).includes(key) || v.includes(key))))
                        : tables.find(x => vs[k].every(v => x.pairs.has(v)) && !vs[k].some(v => x.twoWord.has(v)));
                    if (!t) return;
                    // A generic capture name (#590.3: "col6", "name_5", or
                    // a word it drops, "ip" with exclude("IP")) says
                    // nothing of the codes: the field is named from the
                    // legend's title ("capability_codes_meaning",
                    // "flags_meaning"). A legend with no title ("legend")
                    // keeps the capture's name, as before.
                    const generic = /^col\d+$|_\d+$/.test(p.name) || (p.exclude || []).some(w => snake(w) === p.name);
                    // (A title already a field of the group's, the capture's
                    // name, as before.)
                    const base = generic && t.name !== 'legend' && !names.has(`${t.name}_meaning`) && !names.has(t.name) ? t.name : p.name;
                    let field = `${base}_meaning`;
                    for (let n = 2; names.has(field); n++) field = `${base}_meaning_${n}`;
                    names.add(field);
                    p.lookup = { table: t.name, field };
                    used.add(t);
                });
            });
            walk(g.children);
        });
        walk(groups);
        // One capture name reads one table under one field name on every
        // line of its group, so a record's field doesn't change name.
        const unify = gs => gs.forEach(g => {
            const first = new Map();
            g.lines.forEach(tl => tl.parts.filter(p => isVar(p) && p.lookup).forEach(p => {
                if (!first.has(p.name)) first.set(p.name, p.lookup);
                else if (first.get(p.name).table === p.lookup.table) p.lookup = first.get(p.name);
            }));
            unify(g.children);
        });
        unify(groups);
        return tables.filter(t => used.has(t));
    }

    /** renderLookups writes each table as a json <lookup>, its pairs in legend order. */
    function renderLookups(tables, out) {
        tables.forEach(t => {
            const obj = {};
            t.pairs.forEach((v, k) => (obj[k] = v));
            out.push(`<lookup name="${t.name}" load="json">`, xmlText(JSON.stringify(obj)), '</lookup>');
        });
    }

    /** optMacVars marks the lines with an optional MAC capture, which read the OPT_MAC <vars> regex, and reports whether there is one. */
    function optMacVars(groups) {
        let any = false;
        dataEntries(groups).forEach(({ tl }) => {
            if (tl.parts.some(p => isVar(p) && p.opt && !p.rest && p.type === 'mac')) {
                tl.vars = true;
                any = true;
            }
        });
        return any;
    }

    /** noNumberVars: the <vars> regexes of the guard columns' no-number words read (PIPE_NO_NUMBER, #825 item 2), name → regex. */
    function noNumberVars(groups) {
        const out = new Map();
        dataEntries(groups).forEach(({ tl }) => tl.parts.forEach(p => {
            if (!isVar(p) || p.type !== 're' || p.re !== PIPE_NO_NUMBER) return;
            if (p.opt) out.set('OPT_' + PIPE_NO_NUMBER_VAR, `(?:${PIPE_NO_NUMBER})?`);
            else out.set(PIPE_NO_NUMBER_VAR, PIPE_NO_NUMBER);
        }));
        return out;
    }

    function renderGroup(g, out) {
        if (g.lines.length === 0 && g.children.length === 0) return;
        // (A "_" group scoping a table by its header lines, pipeScopes.)
        if (g.raw && g.children.every(c => c.lines.length === 0 && c.children.length === 0)) return;
        out.push(`<group name="${g.name}${g.list ? '*' : ''}">`);
        (g.raw || []).forEach(text => out.push(text));
        g.lines.forEach(tl => out.push(renderLine(tl)));
        g.children.forEach(c => renderGroup(c, out));
        out.push('</group>');
    }

    /**
     * heuristicTemplate builds a template from every sample: a string, an
     * array of strings, or [{name, text}]. Headers, separators and banners
     * (lines with no digit that aren't label: value lines) are ignored by
     * one void group; tables, label: value blocks, statements and indented
     * sections become groups. No <template> wrapper: the engine returns
     * every top-level group without one.
     *
     * It returns within a bounded time for any input (#523): the
     * simulation of template lines against sample lines takes at most
     * opts.simBudget steps (SIM_BUDGET by default, a test may set fewer);
     * past it the template is built again with no simulation.
     * @returns {string}
     */
    // The sample lines Generate's heuristic read as table rows in doubt
    // (#513), per set of samples: [{sample (index), line (1-based)}].
    // checkCandidate fails a heuristic template that reads one. A few sets
    // are kept, the latest first.
    const DOUBTS = new Map();
    // (Per build too: the build with the key=value readings of #984 on,
    // kv, and the one of generate-core/60 keep their rows in doubt apart,
    // so a /60 draft of the same samples, as webmcp's or a rebuild on a
    // cache miss, never stands in for the other's, review r985d S2.)
    const doubtKey = (list, kv = kvOn) => list.map(s => s.text).join('\u0000') + (kv ? '\u0001kv' : '');
    /**
     * engineLines maps each of sample text's lines, as splitLines splits
     * it, to its line number in the engine, which splits on "\n" only: a
     * lone "\r" ends a line here but not there (#694), so a row's doubt
     * is checked on the engine's line that holds it. Returns null when
     * the two count alike.
     */
    function engineLines(text) {
        if (!/\r(?!\r*\n)/.test(text)) return null;
        const out = [];
        let n = 1;
        const re = /\r+\n|\r|\n/g;
        out.push(n);
        let m;
        while ((m = re.exec(text)) !== null) {
            if (m[0] !== '\r') n++;
            out.push(n);
        }
        return out;
    }

    function rememberDoubts(list, lines, wholes, ruled) {
        const at = new Map(list.map((s, i) => [s.name, i]));
        const maps = list.map(s => engineLines(s.text));
        const lineOf = (i, index) => (maps[i] ? maps[i][index] : index + 1);
        const seen = new Set();
        const out = [];
        (lines || []).forEach(L => {
            if (!at.has(L.sample)) return;
            const line = lineOf(at.get(L.sample), L.index);
            const k = `${L.sample}|${line}`;
            if (seen.has(k)) return;
            seen.add(k);
            out.push({ sample: at.get(L.sample), line });
        });
        // (Rows a match must read whole, cell by cell, #965 item 14:
        // checked by positionFailures.)
        out.wholes = [];
        (wholes || []).forEach(L => {
            if (!at.has(L.sample)) return;
            const line = lineOf(at.get(L.sample), L.index);
            const k = `${L.sample}|${line}`;
            if (seen.has(k)) return;
            seen.add(k);
            out.wholes.push({ sample: at.get(L.sample), line });
        });
        // (Rows some lines of their groups read off their rule's columns
        // and some don't, ruleDoubts': checked by positionFailures on the
        // line the engine reads them with.)
        out.ruled = [];
        (ruled || []).forEach(d => {
            const L = d.L;
            if (!at.has(L.sample)) return;
            const line = lineOf(at.get(L.sample), L.index);
            if (seen.has(`${L.sample}|${line}`)) return;
            out.ruled.push({ sample: at.get(L.sample), line, runs: d.runs, bad: d.bad });
        });
        const key = doubtKey(list);
        DOUBTS.delete(key);
        DOUBTS.set(key, out);
        while (DOUBTS.size > 8) DOUBTS.delete(DOUBTS.keys().next().value);
    }

    /**
     * rememberPins keeps, with a set of samples' rows in doubt, the
     * variables pinColumns gave a column() check (#838): "name\u0000HDR"
     * of each, by its final name.
     */
    function rememberPins(list, groups, audited) {
        const pins = new Set();
        const heads = new Map();
        dataEntries(groups).forEach(({ tl }) => tl.parts.forEach(p => {
            if (!isVar(p)) return;
            if (p.column) pins.add(`${p.name}\u0000${p.column}`);
            // (A name of two header texts is checked by neither.)
            if (p.audit) heads.set(p.name, heads.has(p.name) && heads.get(p.name) !== p.audit ? '' : p.audit);
        }));
        const out = DOUBTS.get(doubtKey(list));
        if (!out) return;
        out.pins = pins;
        const at = new Map(list.map((s, i) => [s.name, i]));
        const seen = new Set();
        out.audits = [];
        const maps = list.map(s => engineLines(s.text));
        (audited || []).forEach(L => {
            if (!at.has(L.sample)) return;
            const m = maps[at.get(L.sample)];
            const line = m ? m[L.index] : L.index + 1;
            const k = `${L.sample}|${line}`;
            if (seen.has(k)) return;
            seen.add(k);
            out.audits.push({ sample: at.get(L.sample), line });
        });
        out.auditHeads = heads;
    }

    /**
     * positionDoubts is the sample lines heuristicTemplate reads as rows in
     * doubt, for these samples (#513); opts.keyValue: those of the build
     * with the #984 readings on (heuristicCandidate's 'kept').
     */
    function positionDoubts(samples, opts = {}) {
        const list = normalizeSamples(samples);
        const kv = !!opts.keyValue;
        if (!DOUBTS.has(doubtKey(list, kv))) heuristicTemplate(samples, { keyValue: kv });
        return DOUBTS.get(doubtKey(list, kv)) || [];
    }

    /**
     * heuristicTemplate builds the template with the tab reading of #925
     * (tabs after a line's first word at their 8-column stops, a tab
     * indent by its width in a tabIndented table) and keeps it only when
     * it is sound: every line whose tabs it set to their stops is a line
     * of a table read under a header (whose columns column() checks), and
     * one with a tab in its indent a line of a table tabIndented reads. A
     * run of rows with no header, or a line of no table, is never read
     * so: nothing there checks the columns the stops would give. Else, or when
     * nothing was read so, it builds again as before #925, so the
     * template, its doubts and gate 1 are those of generate-core/56, byte
     * for byte (#963 review r963e). The decision is for the whole input:
     * a tabbed line the reading can't place anywhere in it turns the
     * reading off for every table (a known limit, #963 review r963f).
     */
    /**
     * leadDoubted: a header the #966 rule read a row under (by its text)
     * is in doubt wherever it stands, in any sample: the line under it
     * (past rule lines) looks like a row with an empty first cell, which
     * no row above places; or the line above it does, or is a row at its
     * indent lined up with it, so the "header" may be a row of a table
     * above (taken for a second header, or under the real header and a
     * first row read as header lines). Positions alone don't tell those
     * readings apart, so the rule is off for the input (#966).
     */
    function leadDoubted(reading) {
        const lead = (r, h) => !!r && r.kind !== 'blank' && r.tokens.length >= 1 && r.indent.length > h.ind && r.tokens[0].start > h.end;
        return reading.alls.some(all => all.some(ls => ls.some((L, k) => {
            const h = L.kind !== 'blank' && reading.heads.get(L.raw);
            if (!h || L.indent.length !== h.ind) return false;
            let m = k + 1;
            while (m < ls.length && ls[m].kind === 'sep') m++;
            const p = ls[k - 1];
            return lead(ls[m], h) || lead(p, h) || (!!p && (p.kind === 'data' || p.kind === 'text') && p.tokens.length >= 2 && p.indent === L.indent && aligned(L, p));
        })) || all.some(ls => left(ls, reading)));
    }

    /**
     * left: a line after a header the #966 rule read a row under, in any
     * sample, laid out as such a row (indented past the header, its first
     * word past the first header cell, each of its cells starting or
     * ending where a later header cell does) that the rule didn't place:
     * one left in "sections" after a table that stopped for another
     * reason (#1038 review r1038a).
     */
    function left(ls, reading) {
        let under = [];
        for (const L of ls) {
            if (L.kind === 'blank') continue;
            const h = reading.heads.get(L.raw);
            if (h && L.indent.length === h.ind) { if (!under.includes(h)) under.push(h); continue; }
            if (!under.length || L.tokens.length < 1 || reading.placed.has(lineKey(L))) continue;
            for (const x of under) {
                if (L.indent.length > x.ind && L.tokens[0].start > x.end && chunksOf(L).every(ch => x.starts.has(ch[0].start) || x.ends.has(ch[ch.length - 1].end))) return true;
            }
        }
        return false;
    }

    function heuristicTemplate(samples, opts = {}) {
        // (The #966 reading of rows with an empty first cell, emptyLead in
        // tableRowsBy, is decided for the whole input too: kept when it
        // placed a row and no line that looks like such a row was left
        // unplaced, else the input is built with it off, as
        // generate-core/67 built it, byte for byte.)
        const outerLead = leadReading;
        try {
            const reading = { on: true, hit: false, miss: false, heads: new Map(), alls: [], placed: new Set() };
            leadReading = reading;
            let out, stopped = false;
            try {
                out = heuristicTabbed(samples, opts);
            } catch (err) {
                if (!(err instanceof LeadOff && err.reading === reading)) throw err;
                stopped = true;
            }
            if (!stopped && !reading.hit) return out;
            if (!stopped && !reading.miss && !leadDoubted(reading)) return out;
            leadReading = { on: false };
            return heuristicTabbed(samples, opts);
        } finally {
            leadReading = outerLead;
        }
    }

    function heuristicTabbed(samples, opts = {}) {
        const outer = tabReading;
        const outerKv = kvOn;
        kvOn = !!opts.keyValue;
        try {
            tabReading = { on: true, set: new Set(), read: new Set(), headed: new Set() };
            const out = heuristicRun(samples, opts);
            const lines = new Map(normalizeSamples(samples).map(s => [s.name, splitLines(s.text)]));
            const loose = [...tabReading.set].filter(k => (/^[ \t]*\t/.test(lineOfKey(lines, k)) ? !tabReading.read.has(k) : !tabReading.headed.has(k)));
            if (!tabReading.set.size && !tabReading.read.size) {
                // (Nothing read so: the build is the one before #925.)
                lastTabReading = 'none';
                return out;
            }
            if (!loose.length) {
                lastTabReading = 'on';
                return out;
            }
            tabReading = { on: false };
            lastTabReading = 'off';
            return heuristicRun(samples, opts);
        } finally {
            tabReading = outer;
            kvOn = outerKv;
        }
    }

    /**
     * heuristicCandidate builds the heuristic template and checks it
     * (checkCandidate, generator "heuristic"), with the key=value readings
     * of #984 only where they change no gate 1 verdict on the training
     * samples: it builds generate-core/60's template for the same samples
     * (heuristicTemplate) and the one with the readings (keyValue), and
     * where they differ checks 60's first. If 60's fails gate 1, or the
     * check gives an error, 60's template is the candidate, byte for byte
     * (#984 review r985c M1: a failure the readings remove may be the only
     * sign a row reads wrong, whatever the characters that made it). If
     * 60's passes and the one with the readings fails gate 1 or errors,
     * 60's too (review r985d S1: a reading that adds a failure may turn a
     * right read loud; the wrong→loud gains, 60 dropping rows to its void
     * group, are given up). Else the one with the readings. The check is
     * on the training samples, the gate checkCandidate runs;
     * heuristicTemplate alone, with no engine, builds 60's. Each template
     * is checked with the rows in doubt of its own build (positionDoubts,
     * opts.keyValue). And 60's where the output with the readings holds
     * any of the samples' key= words in a captured value (review r985d
     * M1: a key= word is never a value).
     * @returns {Promise<object>} checkCandidate's result, plus keyValue:
     *   'same' (the readings change nothing), 'kept' or 'off' (60's kept).
     *   A later check of a 'kept' template passes keyValue: true.
     */
    async function heuristicCandidate(engine, source, samples, opts = {}) {
        const check = opts.check || {};
        // (Through the api, so a stand-in heuristicTemplate, as tests set,
        // is the one checked.)
        const plain = api.heuristicTemplate(samples, Object.assign({}, opts, { keyValue: false }));
        const read = api.heuristicTemplate(samples, Object.assign({}, opts, { keyValue: true }));
        const run = (tpl, kv) => checkCandidate(engine, source, tpl, Object.assign({ generator: 'heuristic' }, check, { keyValue: kv }));
        const before = await run(plain, false);
        if (read === plain) return Object.assign(before, { keyValue: 'same' });
        if (before.error || !before.gate1.passed) return Object.assign(before, { keyValue: 'off' });
        const after = await run(read, true);
        if (after.error || !after.gate1.passed) return Object.assign(before, { keyValue: 'off' });
        // (Review r985d M1: a key= word is layout, never a value. Where the
        // readings' output on the samples holds any of the samples' key=
        // words in a captured value, as key=value rows under a header the
        // readings drop read as word columns (interface=core), 60's is
        // kept, even where 60's holds more: fewer such words is no sign the
        // other values read right.)
        if (keyWords(after, sampleKeys(samples)) > 0) return Object.assign(before, { keyValue: 'off' });
        return Object.assign(after, { keyValue: 'kept' });
    }

    /**
     * sampleKeys is the set of key names of the samples' key= words (a word
     * starting KEY=, as EQ_KEY reads a pair: "in/out=" too, review r985e
     * M1). Samples as heuristicTemplate takes them: a string, or a list of
     * strings or {name, text} (review r985e S2).
     */
    const KEY_WORD = EQ_KEY;
    function sampleKeys(samples) {
        const keys = new Set();
        for (const s of normalizeSamples(samples)) {
            for (const w of s.text.split(/\s+/)) {
                const m = KEY_WORD.exec(w);
                if (m) keys.add(m[1]);
            }
        }
        return keys;
    }

    /** keyWords counts the words of a check result's captured values that start with a key of keys and "=" (a key= word read as a value). */
    function keyWords(result, keys) {
        let n = 0;
        const walk = v => {
            if (typeof v === 'string') {
                for (const w of v.split(/\s+/)) {
                    const m = KEY_WORD.exec(w);
                    if (m && keys.has(m[1])) n++;
                }
            } else if (v && typeof v === 'object') {
                Object.values(v).forEach(walk);
            }
        };
        for (const s of result.samples || []) walk(s.output);
        return n;
    }

    /** heuristicBefore builds the template with the tab reading of #925 off, as heuristicTemplate falls back to (for tests, #963 review r963f). */
    function heuristicBefore(samples, opts = {}) {
        const outer = tabReading;
        try {
            tabReading = { on: false };
            return heuristicRun(samples, opts);
        } finally {
            tabReading = outer;
        }
    }

    function heuristicRun(samples, opts = {}) {
        // (Again when "#" names clashed in a header after a header of
        // another sample had taken that name plainly, or a "#" column was
        // renamed to one it sits beside elsewhere, columnNames.)
        const build = order => {
            markNames = { clash: new Map(), plain: new Set(), together: new Set(), renamed: new Set(), order };
            let out = heuristicOnce(samples, opts);
            // (Each build only adds to clash and together: a few builds at
            // most.)
            for (let pass = 0; pass < 3; pass++) {
                if (![...markNames.plain].some(n => markNames.clash.has(n)) && ![...markNames.renamed].some(k => markNames.together.has(k))) break;
                markNames.plain = new Set();
                markNames.renamed = new Set();
                out = heuristicOnce(samples, opts);
            }
            return out;
        };
        allowNotequal = (opts.allowlistVersion || 0) >= 6;
        try {
            const out = build(new Map());
            // (Clashing spellings numbered in the order the samples showed
            // them: once more, numbered in sorted order, so the names don't
            // hang on the samples' order, #818.)
            const sorted = new Map([...markNames.clash].map(([b, ks]) => [b, [...ks.keys()].sort()]));
            if ([...markNames.clash].some(([b, ks]) => sorted.get(b).some((sp, k) => ks.get(sp) !== k + 1))) return build(sorted);
            return out;
        } finally {
            markNames = null;
            allowNotequal = false;
        }
    }

    function heuristicOnce(samples, opts) {
        // (A join of rows of one key=value pair that changed the reading
        // of rows it did not touch, kvClash in eqGroup: the build again,
        // as on generate-core/60, #984; the names it marked are undone.)
        const copy = m => m && { clash: new Map([...m.clash].map(([b, ks]) => [b, new Map(ks)])), plain: new Set(m.plain), together: new Set(m.together), renamed: new Set(m.renamed), order: m.order };
        const marks = copy(markNames);
        kvClash = false;
        kvHeads = new Map();
        kvCounts = new Map();
        kvOpen = false; kvJoin = false;
        kvVoided = new Set();
        let out, voided;
        try {
            out = heuristicBuild(samples, opts);
        } finally {
            voided = kvVoided;
            kvVoided = null;
        }
        // The readings must not leave to the void group a key=value row
        // 60's build reads (review r985k M2: a join brought "rx/tx=10 pps
        // status=1500" into a table whose spaced values on two keys then
        // voided every row of it, gate 1 passing on what was left): 60's
        // build is made, and where the readings leave void a row 60's
        // build reads, it is the build. Kept, the readings keep their own
        // rows in doubt, pins and tab reading: 60's build, made after,
        // does not stand in for them (review r985l S1).
        if (!kvClash && !kvOff && voided.size) {
            const key = doubtKey(normalizeSamples(samples));
            const doubts = DOUBTS.get(key);
            const tab = tabReading && tabReading.on ? { set: tabReading.set, read: tabReading.read, headed: tabReading.headed } : null;
            const reads = heuristicOnce60(samples, opts, copy(marks));
            if ([...voided].some(k => !reads.voided.has(k))) return reads.out;
            markNames = reads.keep;
            DOUBTS.delete(key);
            if (doubts) DOUBTS.set(key, doubts);
            if (tab) Object.assign(tabReading, tab);
            return out;
        }
        if (!kvClash) return out;
        if (marks) markNames = marks;
        kvForce = true;
        try {
            return heuristicBuild(samples, opts);
        } finally {
            kvForce = false;
            kvClash = false;
            kvHeads = new Map();
            kvCounts = new Map();
            kvOpen = false; kvJoin = false;
        }
    }

    // heuristicOnce60: 60's build (kvForce), with the key=value rows it
    // leaves void; markNames is set to marks (a copy) first, as for kvClash.
    function heuristicOnce60(samples, opts, marks) {
        const keep = markNames;
        if (marks) markNames = marks;
        kvForce = true;
        kvVoided = new Set();
        try {
            const out = heuristicBuild(samples, opts);
            return { out, voided: kvVoided, keep };
        } finally {
            kvForce = false;
            kvVoided = null;
            kvClash = false;
            kvHeads = new Map();
            kvCounts = new Map();
            kvOpen = false; kvJoin = false;
        }
    }

    function heuristicBuild(samples, opts) {
        const list = normalizeSamples(samples);
        let built;
        joinRead = new WeakSet();
        budget = { steps: 0, limit: opts.simBudget === undefined ? SIM_BUDGET : opts.simBudget, cache: new Map(), out: false };
        try {
            try {
                built = buildHeuristic(list);
                guardCatchAll(built.ctx, built.groups);
                selfCheck(built.ctx, built.groups, built.all);
                splitDoubts(built.ctx, built.groups);
                built.tables = addLookups(built.ctx, built.groups, built.all);
                pinColumns(built.ctx, built.groups, built.all);
                headerDoubts(built.ctx, built.groups, built.all);
                // (The doubt passes after the build read with their own
                // steps: running out in them leaves the template as built,
                // with the doubts found so far, #966.)
                const spent = budget.steps;
                budget.steps = 0;
                try {
                    strayDoubts(built.ctx, built.groups, built.all);
                    sparseDoubts(built.ctx, built.groups, built.all);
                    ruleDoubts(built.ctx, built.groups, built.all);
                    joinDoubts(built.ctx, built.groups, built.all);
                } catch (err) {
                    if (!(err instanceof BudgetExceeded)) throw err;
                } finally {
                    budget.steps = spent;
                }
            } catch (err) {
                if (!(err instanceof BudgetExceeded)) throw err;
                // Out of simulation steps: the same structure, built with
                // no simulation (starts from where the lines came from, no
                // exclude()).
                budget.out = true;
                built = buildHeuristic(list);
                built.noSim = true;
                guardCatchAll(built.ctx, built.groups);
                guardUntyped(built.ctx, built.groups, built.all);
                unpinnedDoubts(built.ctx, built.groups);
                headerDoubts(built.ctx, built.groups, built.all);
            }
        } finally {
            budget = null;
        }
        const { ctx, groups } = built;
        keepZeros(groups, built.all);
        const kept = new Set();
        const walk = gs => gs.forEach(x => {
            kept.add(x);
            walk(x.children || []);
        });
        walk(groups);
        rememberDoubts(list, ctx.doubts.filter(d => kept.has(d.g) || d.g === ANY_GROUP).map(d => d.L), ctx.wholes, ctx.ruled.filter(d => kept.has(d.g)));
        const audited = ctx.audits.filter(d => kept.has(d.g)).map(d => d.L);
        releaseSplitNames(groups);
        renameFunctionNames(groups);
        renameChildren(ctx, groups);
        splitPinned(groups);
        rememberPins(list, groups, audited);
        const out = [];
        renderLookups(built.tables || [], out);
        // Scoped "|" tables (#920) before <vars>: a table left unmatched
        // there reads no <vars> regex.
        const shown = pipeScopes(ctx, groups);
        const notVars = notWordVars(shown);
        const optMac = optMacVars(shown);
        const noNumber = noNumberVars(shown);
        if (optMac || notVars.size || noNumber.size) {
            out.push('<vars>');
            if (optMac) out.push(`${OPT_MAC} = ${JSON.stringify(`(?:${SIM.mac})?`)}`);
            notVars.forEach((re, name) => out.push(`${name} = ${JSON.stringify(re)}`));
            noNumber.forEach((re, name) => out.push(`${name} = ${JSON.stringify(re)}`));
            out.push('</vars>');
        }
        // (The key=value rows the build leaves void, from its final void
        // group: not a discarded attempt's, nor a void later undone,
        // review r985l S2.)
        if (kvVoided) {
            kvVoided.clear();
            ctx.voidLines.forEach(L => {
                if (L.tokens && (L.eq || eqOf(L.tokens, 1)) && ctx.voidTextOf && ctx.voids.has(ctx.voidTextOf.get(L))) kvVoided.add(L.sample + '\u0000' + L.index);
            });
        }
        if (ctx.voids.size > 0) {
            out.push('<group void="">', ...ctx.voids.keys(), '</group>');
        }
        shown.forEach(g => renderGroup(g, out));
        if (opts.explain && out.length) {
            out.unshift('<doc>', ...explainNotes(list, ctx, groups, built.tables || [], !!built.noSim).map(xmlText), '</doc>');
        }
        return out.join('\n') + (out.length ? '\n' : '');
    }

    // ------------------------------------------------ explanations (#562)

    // DOC_RE is a <doc> tag and its body, with the line end after it. Gate 1
    // refuses a "</doc" inside a <doc> (#581), so its body ends at the first.
    const DOC_RE = /<doc(?:\s[^>]*)?>[\s\S]*?<\/doc\s*>[ \t]*\n?/gi;
    const HEURISTIC_STAMP = /Generated by generate-core\/\d+ \(the Generate heuristic\)/;

    /** stripDoc is a template less its <doc> tags (#581): what goes into a model's prompt. */
    function stripDoc(template) {
        return String(template || '').replace(DOC_RE, '');
    }

    /**
     * stripHeuristicDoc is a model's template less any <doc> that carries
     * the heuristic's stamp (explainNotes): a hybrid or refined template is
     * not the heuristic's, and its notes don't describe it (#581). A <doc>
     * of the model's own is kept.
     */
    function stripHeuristicDoc(template) {
        return String(template || '').replace(DOC_RE, d => (HEURISTIC_STAMP.test(d) ? '' : d));
    }

    /**
     * lineList writes sample lines as "sample 1 lines 2-3, 7; sample 2
     * line 4": each sample by its place in the list given (never its
     * name, which may hold a host name), its lines numbered from 1, runs
     * joined, at most 6 runs a sample and 3 samples.
     */
    function lineList(lines, order) {
        const bySample = new Map();
        lines.forEach(L => {
            const k = order.get(L.sample);
            if (!bySample.has(k)) bySample.set(k, new Set());
            bySample.get(k).add(L.index + 1);
        });
        const keys = [...bySample.keys()].sort((a, b) => a - b);
        const parts = keys.slice(0, 3).map(k => {
            const ns = [...bySample.get(k)].sort((a, b) => a - b);
            const runs = [];
            ns.forEach(n => {
                const r = runs[runs.length - 1];
                if (r && r[1] === n - 1) r[1] = n;
                else runs.push([n, n]);
            });
            const shown = runs.slice(0, 6).map(([a, b]) => (a === b ? `${a}` : `${a}-${b}`));
            if (runs.length > 6) shown.push(`and ${runs.length - 6} more runs`);
            return `sample ${k} line${ns.length > 1 ? 's' : ''} ${shown.join(', ')}`;
        });
        if (keys.length > 3) parts.push(`and ${keys.length - 3} more samples`);
        return parts.join('; ');
    }

    /** nameList joins names, at most max of them. */
    const nameList = (ns, max = 12) => ns.slice(0, max).join(', ') + (ns.length > max ? `, and ${ns.length - max} more` : '');

    /**
     * explainNotes is the text of the <doc> heuristicTemplate writes with
     * opts.explain (#562): fixed sentences about its choices, naming only
     * sample line numbers and the names the template itself defines
     * (groups, fields, tables), never a sample's text or name. What gate 1
     * checks (a lookup's legend source) is kept apart from the heuristic's
     * own reading of the samples. Returns its lines, as plain text.
     */
    function explainNotes(list, ctx, groups, tables, noSim) {
        const order = new Map(list.map((s, i) => [s.name, i + 1]));
        const notes = [
            `Generated by ${GENERATOR_VERSION} (the Generate heuristic) from ${list.length} sample${list.length === 1 ? '' : 's'}: fixed text about its choices, for people. Gate 1 never reads these notes.`,
            'Sample lines are numbered from 1, samples in the order they were given.',
        ];
        const vars = [];
        const walk = (gs, fn, parent) => gs.forEach(g => {
            fn(g, parent);
            walk(g.children, fn, g);
        });
        walk(groups, g => g.lines.forEach(tl => tl.parts.filter(isVar).forEach(p => vars.push({ p, tl }))));
        if (tables.length) {
            notes.push('', 'Facts gate 1 checks against the samples:');
            tables.forEach(t => {
                const readers = [];
                vars.forEach(({ p }) => {
                    const r = `${p.name} reads it, adding ${p.lookup && p.lookup.field}`;
                    if (p.lookup && p.lookup.table === t.name && !readers.includes(r)) readers.push(r);
                });
                notes.push(`- lookup ${t.name}: its pairs are the legend ${lineList(t.lines, order)} hold${t.lines.length === 1 ? 's' : ''}, which the void group ignores; ${readers.join('; ')}`);
            });
        }
        notes.push('', "The heuristic's choices (its own reading of the samples):");
        const kept = [...new Set(ctx.voidLines.filter(L => ctx.voidTextOf && ctx.voids.has(ctx.voidTextOf.get(L))))];
        if (kept.length) {
            // Each line is labelled by what the heuristic read it as
            // (addVoid's why); a line it read as nothing more is just
            // ignored (#581).
            const kinds = [['header lines', []], ['separator lines', []], ['legend lines', []], ['continuation lines under a record\'s first line', []], ['other ignored lines', []]];
            kept.forEach(L => {
                const why = (ctx.voidWhy && ctx.voidWhy.get(L)) || 'other';
                const k = L.kind === 'sep' || why === 'sep' ? 1 : why === 'legend' || legendPairs(L.raw).length >= 2 ? 2
                    : why === 'header' || L.overSep || L.overRows || L.stack ? 0 : why === 'continuation' ? 3 : 4;
                kinds[k][1].push(L);
            });
            const said = kinds.filter(k => k[1].length).map(([what, ls]) => `${what} (${lineList(ls, order)})`);
            notes.push(`- void group: ignores ${kept.length === 1 ? '1 sample line, which reaches' : `${kept.length} sample lines, which reach`} no output: ${said.join('; ')}`);
        }
        const macs = [...new Set(vars.filter(({ p, tl }) => tl.vars && p.opt && !p.rest && p.type === 'mac').map(({ p }) => p.name))];
        if (macs.length) {
            notes.push(`- <vars> ${OPT_MAC}: an optional MAC address, a regex with | written in <vars> since | can't be written inside re(); ${nameList(macs)} read${macs.length === 1 ? 's' : ''} it`);
        }
        const noNums = [...new Set(vars.filter(({ p }) => p.type === 're' && p.re === PIPE_NO_NUMBER).map(({ p }) => p.name))];
        if (noNums.length) {
            notes.push(`- <vars> ${PIPE_NO_NUMBER_VAR}: a word that is no number, signed or not, so a numbered header's row is never read as a row; a regex with | written in <vars> since | can't be written inside re(); ${nameList(noNums)} read${noNums.length === 1 ? 's' : ''} it`);
        }
        // A group with no lines and no child groups isn't written
        // (renderGroup), so no note names it.
        const written = g => g.lines.length > 0 || g.children.length > 0;
        walk(groups, (g, parent) => {
            if (!written(g)) return;
            const fields = [];
            g.lines.forEach(tl => tl.parts.filter(isVar).forEach(p => {
                [p.keyName, p.name, p.lookup && p.lookup.field].forEach(n => {
                    if (n && !fields.includes(n)) fields.push(n);
                });
            }));
            const kids = g.children.filter(written).map(c => c.name);
            const where = parent ? ` (in ${parent.name})` : '';
            const shape = g.list ? 'a list, one record per line its first line matches' : 'one record';
            const parts = [`- group ${g.name}${where}: ${shape}`];
            if (fields.length) parts.push(`fields ${nameList(fields)}`);
            if (kids.length) parts.push(`groups ${nameList(kids)}`);
            notes.push(parts.join('; '));
        });
        const excluded = [...new Set(vars.filter(({ p }) => p.exclude && p.notVar === undefined).map(({ p }) => p.name))];
        if (excluded.length) {
            notes.push(`- ${nameList(excluded)}: exclude() drops the record a header line the void group ignores would also make`);
        }
        // (#889: notequal(), allowlist v6.)
        const unequal = [...new Set(vars.filter(({ p }) => p.notequal).map(({ p }) => p.name))];
        if (unequal.length) {
            notes.push(`- ${nameList(unequal)}: notequal() drops the record a header line the void group ignores would also make, where the value is that header cell exactly; a value only holding the header word stays (allowlist v6)`);
        }
        // (#838: column() pins, named by field only.)
        const pinned = [...new Set(vars.filter(({ p }) => p.column).map(({ p }) => p.name))];
        if (pinned.length) {
            notes.push(`- ${nameList(pinned)}: column() reads ${pinned.length === 1 ? 'it' : 'each'} only under its own header cell, since word order can't tell those columns apart; a row no line reads that way is unmatched. gottp only: Python TTP's export drops column() and warns`);
        }
        // (#688: a whole-word exclude is a <vars> regex, NOT_<WORD>.)
        const notVars = new Map();
        vars.filter(({ p }) => p.notVar).forEach(({ p }) => notVars.set(p.notVar, [...new Set([...(notVars.get(p.notVar) || []), p.name])]));
        notVars.forEach((names, name) => {
            notes.push(`- <vars> ${name}: any word of its pattern but a header word the void group ignores, so a header line makes no record and a value holding that word is still read; ${nameList(names)} read${names.length === 1 ? 's' : ''} it`);
        });
        if (noSim) {
            notes.push('- built without checking its lines against the samples (the time limit ran out): no exclude() and no lookup; check its output');
        }
        return notes;
    }

    // ------------------------------------------------- checking candidates

    /** Gate 1's rule ids (parser/gate1.go). Any other rule is gate 2's or the check's. */
    const GATE1_RULES = new Set(['compile', 'parse', 'unmatched-line', 'ignore-outside-void', 'ignore-pattern', 'catch-all',
        'uncaptured-digits', 'outside-group', 'double-match', 'dropped-match', 'merge-dropped', 'merge-overwritten', 'merge-with-last', 'allowlist', 'input-routing',
        // (Generate's own, on heuristic templates: positionFailures.)
        'position-doubt']);
    /** Gate 2's rule ids (parser/gate2.go), with the check's schema-missing. */
    const GATE2_RULES = new Set(['schema-module', 'schema-binding', 'standard-module', 'standard-module-missing', 'standard-module-revision', 'standard-module-digest', 'standard-module-unpinned', 'yang-error', 'yang-warning', 'empty-output', 'expect-empty', 'input-group-name', 'input-output-shape', 'non-finite-number', 'schema-missing']);

    const SCRATCH = { platform: 'generate', dir: 'generate/unknown/candidate', command: 'candidate' };
    const SCRATCH_ID = '00000000-0000-4000-8000-000000000000';
    const enc = s => new TextEncoder().encode(s);
    const dec = b => (typeof b === 'string' ? b : new TextDecoder().decode(b));
    const yamlString = s => JSON.stringify(String(s));

    const latestAllowlist = new WeakMap();

    /**
     * latestAllowlistVersion asks the engine for its newest template
     * allowlist version: a check of a human-made parser is judged against
     * the latest, and the result says which.
     */
    async function latestAllowlistVersion(engine) {
        if (latestAllowlist.has(engine)) return latestAllowlist.get(engine);
        const files = scratchFiles({ samples: [{ name: 'probe', text: 'probe 1\n' }] }, '<group name="probe">\nprobe {{ n | DIGIT }}\n</group>\n', { generator: 'human' });
        const res = await engine.engineCheck(files, SCRATCH.dir);
        const v = res.result && res.result.allowlist_version;
        if (!v) throw new Error(`the engine gave no allowlist version: ${res.error || 'no result'}`);
        latestAllowlist.set(engine, v);
        return v;
    }

    /** scratchFiles is a one-parser library holding the candidate, its samples and schema. */
    function scratchFiles(src, template, prov) {
        const dir = src.dir || SCRATCH.dir;
        const files = Object.assign({}, src.libraryFiles || {
            'library.yaml': enc(`format_version: 1\nid: ${SCRATCH_ID}\nname: generate-scratch\n`),
            [`${SCRATCH.platform}/platform.yaml`]: enc(`platform: ${SCRATCH.platform}\n`),
        });
        const id = src.identity || { platform: SCRATCH.platform, software_version: 'unknown', command: SCRATCH.command };
        let m = `format_version: 1\nplatform: ${yamlString(id.platform)}\nsoftware_version: ${yamlString(id.software_version)}\n` +
            `command: ${yamlString(id.command)}\ncommand_stem: ${dir.split('/').pop()}\nprovenance:\n  generator: ${prov.generator}\n`;
        if (prov.allowlistVersion) m += `  allowlist_version: ${prov.allowlistVersion}\n`;
        m += 'samples:\n';
        src.samples.forEach(s => {
            m += `  ${s.name}:\n    software_version: unknown\n    version_source: unknown\n`;
            if (s.expect_empty) m += '    expect_empty: true\n';
            files[`${dir}/samples/${s.name}.txt`] = enc(s.text);
        });
        files[`${dir}/manifest.yaml`] = enc(m);
        files[`${dir}/template.ttp`] = enc(template);
        if (src.schema != null) files[`${dir}/schema.yang`] = enc(src.schema);
        return files;
    }

    /**
     * resolveSource turns a candidate source into {samples, schema, ...}:
     * either {samples, schema?} (pasted samples) or {files, parserDir}, a
     * parser of an open library (path → Uint8Array). For a library parser,
     * its samples (with expect_empty, through engine.engineLoad when the
     * engine has it), its schema, its identity and the library's own
     * library.yaml and platform.yaml are used; its manifest and template
     * are not, since the candidate is checked as a generated template.
     */
    async function resolveSource(engine, source) {
        if (source && source.files && source.parserDir) {
            const dir = source.parserDir.replace(/\/+$/, '');
            const files = source.files;
            const get = p => (files[p] === undefined ? undefined : dec(files[p]));
            let entry = null;
            if (engine.engineLoad) {
                const res = await engine.engineLoad(files);
                entry = res.result && (res.result.parsers || []).find(p => p.parser.path === dir);
            }
            let samples;
            if (entry) {
                samples = entry.samples.map(s => ({ name: s.name, text: get(s.path) || '', expect_empty: !!s.expect_empty }));
            } else {
                samples = Object.keys(files).filter(p => p.startsWith(`${dir}/samples/`) && p.endsWith('.txt'))
                    .sort().map(p => ({ name: p.slice(dir.length + 9, -4), text: get(p), expect_empty: false }));
            }
            const platformDir = dir.split('/')[0];
            const libraryFiles = {};
            ['library.yaml', `${platformDir}/platform.yaml`].forEach(p => {
                if (files[p] !== undefined) libraryFiles[p] = files[p];
            });
            const identity = entry ? { platform: entry.parser.platform, software_version: entry.parser.software_version, command: entry.parser.command } : null;
            return {
                samples, schema: source.schema !== undefined ? source.schema : get(`${dir}/schema.yang`),
                dir: identity ? dir : undefined, identity: identity || undefined, libraryFiles: identity ? libraryFiles : undefined,
            };
        }
        const samples = normalizeSamples(source && source.samples !== undefined ? source.samples : source);
        return { samples, schema: source && source.schema != null ? source.schema : undefined };
    }

    /** digitTokens counts the digit-bearing tokens in an output's values. */
    function digitTokens(v) {
        if (v === null || v === undefined) return 0;
        if (Array.isArray(v)) return v.reduce((n, x) => n + digitTokens(x), 0);
        if (typeof v === 'object') return Object.values(v).reduce((n, x) => n + digitTokens(x), 0);
        if (typeof v === 'number') return 1;
        return String(v).split(/\s+/).filter(t => /\d/.test(t)).length;
    }

    /** countGroups counts a template's <group> tags, void ones included. */
    function countGroups(template) {
        // (Sibling groups of one opening tag, one right after the other, are
        // one: Generate writes a pinned table one group per line, all of the
        // table's name (splitPinned, #838), and the split is no more
        // structure for rankCandidates' last tie-break.)
        const text = String(template);
        const stack = [];
        const prev = [null];
        let n = 0;
        for (const m of text.matchAll(/<group(?=[\s>])[^>]*>|<\/group\s*>/g)) {
            const d = stack.length;
            if (m[0][1] === '/') {
                const open = stack.pop();
                if (open !== undefined) prev[stack.length] = { tag: open, end: m.index + m[0].length };
                continue;
            }
            const p = prev[d];
            if (!(p && p.tag === m[0] && /^\s*$/.test(text.slice(p.end, m.index)))) n++;
            stack.push(m[0]);
            prev[d + 1] = null;
        }
        return n;
    }

    /**
     * checkCandidate runs a candidate template through the engine: gate 1
     * over every sample (engineCheck, as a generated template, so leaving
     * the allowlist fails), gate 2 when a schema is given, and each
     * sample's output (engineParse). The verdict is the engine's.
     *
     * @param {{engineCheck: Function, engineParse: Function, engineLoad?: Function}} engine
     * @param {object} source {samples: [...], schema?} or {files, parserDir, schema?}
     * @param {string} template
     * @param {object} [opts] {generator: 'heuristic'|'model'|'hybrid' (default 'model'), allowlistVersion,
     *   keyValue: a heuristic template built with the #984 readings on (heuristicCandidate's 'kept'), checked
     *   with that build's rows in doubt}
     * @returns {Promise<CandidateResult>} {template, generator, error, gate1: {passed, failures},
     *   gate2: {passed, failures}|null, failures, warnings, samples: [{sample, unmatched, unmatchedLines,
     *   gate1Passed, gate2Passed, output}], unmatched, capturedDigitTokens, groups, allowlistVersion}.
     *   A sample with no output (the template doesn't compile, or its parse
     *   failed) counts every non-blank line as unmatched. Sample names are
     *   normalizeSamples' for pasted samples.
     */
    /**
     * positionFailures is a heuristic template's position-doubt failures
     * (#513): each sample line the heuristic read as a table row in doubt
     * (positionDoubts: one whose columns can't be told apart by position)
     * that a template line matches, whatever group the line is in. Such a
     * row's values would be a guess, so it must be left unmatched. Read
     * from the engine's source map (compileTemplate and parseTemplate);
     * an engine without them checks nothing.
     */
    /**
     * checkedRead: match m (a source map's) reads each of its variables
     * with the column("HDR") check Generate gave that variable for these
     * samples (pins, rememberPins'): on its template line, each variable
     * it read holds column() of that header (#838). A model's template
     * that pins otherwise is not taken on trust: its rows stay in doubt.
     */
    function checkedRead(m, tplLines, pins) {
        if (!pins.size) return false;
        const text = tplLines[(m.TemplateLine || 0) - 1];
        if (!text) return false;
        const exprs = new Map();
        for (const x of text.matchAll(/\{\{\s*([^\s|}]+)(.*?)\}\}/g)) {
            if (exprs.has(x[1])) return false;
            exprs.set(x[1], x[2]);
        }
        return Object.keys(m.Variables || {}).every(n => {
            const e = exprs.get(n);
            const c = e && [...e.matchAll(/\|\s*column\("([^"]*)"\)/g)];
            return !!c && c.length === 1 && pins.has(`${n}\u0000${c[0][1]}`);
        });
    }

    /**
     * offColumn: match m reads row raws[at] with a one-word value under
     * another column's header than its own (auditFamily's p.audit), by the
     * column rule of ADR 0007: the header is the nearest line above
     * holding the match's header texts, and the value fails the rule
     * (it touches another cell of it).
     */
    function offColumn(m, raws, at, heads) {
        const vars = Object.entries(m.Variables || {});
        if (!vars.length || vars.some(([n]) => !heads.get(n))) return false;
        const hs = [...new Set(vars.map(([n]) => heads.get(n)))];
        const raw = raws[at];
        if (raw === undefined) return false;
        const cells = headerAbove(raws, at, hs);
        if (!cells) return false;
        // (The source map's columns are byte offsets; a span is in display
        // columns, tabs expanded to 8.)
        const bytes = new TextEncoder().encode(raw);
        const idx = b => new TextDecoder().decode(bytes.slice(0, b)).length;
        const col = i => Array.from(expandTabs(raw.slice(0, i))).length;
        return vars.some(([n, v]) => {
            const a = idx(v.StartCol), b = idx(v.EndCol);
            const text = raw.slice(a, b).trim();
            if (text === '' || /\s/.test(text)) return false;
            const span = { start: col(a), end: col(b) };
            const h = heads.get(n);
            if (columnPass(cells, h, span)) return false;
            const other = [...cells.named].filter(([x]) => x !== h).map(([, c]) => c).concat(cells.others);
            return other.some(c => overlap(span, c) > 0);
        });
    }

    /**
     * readWhole: match m reads no value from row raw, or reads a value
     * from each of its non-empty cells (the text between its "|"), each
     * variable a whole word or words of one cell: no cell kept as
     * template text, no word cut, none run into the next cell (#965 item
     * 14). A word beside a value may be kept as text: "| Total: 2 |
     * errors: 0 |" read by "| Total: {{ total }} | errors: {{ errors }}
     * |" passes, as at generate-core/57 (r967a MUST-FIX 1); "| 192.0.2.39
     * | up" read with "up" as text, a value lost, and "| 192.0.2.39 |"
     * read as "{{ a }}.{{ b }}", cut, don't. By positions and spacing
     * only.
     */
    function readWhole(m, raw) {
        const vars = Object.values(m.Variables || {});
        if (raw === undefined || vars.length === 0) return true;
        const bytes = new TextEncoder().encode(raw);
        const idx = b => new TextDecoder().decode(bytes.slice(0, b)).length;
        const spans = vars.map(v => {
            const x = idx(v.StartCol);
            const y = idx(v.EndCol);
            const t = raw.slice(x, y);
            const s = x + (t.length - t.trimStart().length);
            return [s, s + t.trim().length];
        }).filter(([x, y]) => y > x);
        const cells = [];
        let at = 0;
        raw.split('|').forEach(piece => {
            const lead = piece.length - piece.trimStart().length;
            const text = piece.trim();
            if (text !== '') cells.push([at + lead, at + lead + text.length]);
            at += piece.length + 1;
        });
        const edge = q => q <= 0 || q >= raw.length || /[\s|]/.test(raw[q]);
        const inCell = ([x, y]) => cells.some(([a, c]) => x >= a && y <= c);
        if (!spans.every(([x, y]) => inCell([x, y]) && edge(x - 1) && edge(y))) return false;
        return cells.every(([a, c]) => spans.some(([x, y]) => x >= a && y <= c));
    }

    /**
     * ruledSig: the values match m reads from row raw, counted per run of
     * its rule (runs, [start, end] in characters; the row has no tab), as
     * ruleDoubts' sig gives them: "1,1,0" a value in each of the first two
     * runs, none in the third. A value off every run, or in two, gives
     * no count (null).
     */
    function ruledSig(m, raw, runs) {
        if (raw === undefined) return null;
        const bytes = new TextEncoder().encode(raw);
        const idx = b => new TextDecoder().decode(bytes.slice(0, b)).length;
        const n = runs.map(() => 0);
        for (const v of Object.values(m.Variables || {})) {
            const a = idx(v.StartCol), t = raw.slice(a, idx(v.EndCol));
            const x = a + (t.length - t.trimStart().length), y = x + t.trim().length;
            if (y <= x) continue;
            const c = runs.findIndex(([s, e]) => x >= s && y <= e);
            if (c < 0) return null;
            n[c]++;
        }
        return n.join(',');
    }

    async function positionFailures(engine, samples, template, kv = false) {
        if (!engine || typeof engine.compileTemplate !== 'function' || typeof engine.parseTemplate !== 'function') return [];
        const out = [];
        try {
            const doubts = positionDoubts(samples, { keyValue: kv });
            const audits = doubts.audits || [];
            const wholes = doubts.wholes || [];
            const ruled = doubts.ruled || [];
            if (doubts.length === 0 && audits.length === 0 && wholes.length === 0 && ruled.length === 0) return [];
            const pins = doubts.pins || new Set();
            const tplLines = String(template).split('\n');
            const compiled = await engine.compileTemplate(template);
            const bySample = new Map();
            const auditsOf = new Map();
            doubts.forEach(d => {
                if (!bySample.has(d.sample)) bySample.set(d.sample, []);
                bySample.get(d.sample).push(d.line);
            });
            audits.forEach(d => {
                if (!bySample.has(d.sample)) bySample.set(d.sample, []);
                if (!auditsOf.has(d.sample)) auditsOf.set(d.sample, new Set());
                auditsOf.get(d.sample).add(d.line);
            });
            const wholesOf = new Map();
            wholes.forEach(d => {
                if (!bySample.has(d.sample)) bySample.set(d.sample, []);
                if (!wholesOf.has(d.sample)) wholesOf.set(d.sample, new Set());
                wholesOf.get(d.sample).add(d.line);
            });
            const ruledOf = new Map();
            ruled.forEach(d => {
                if (!bySample.has(d.sample)) bySample.set(d.sample, []);
                if (!ruledOf.has(d.sample)) ruledOf.set(d.sample, new Map());
                const m = ruledOf.get(d.sample);
                if (!m.has(d.line)) m.set(d.line, []);
                m.get(d.line).push(d);
            });
            for (const [i, lines] of bySample) {
                const s = samples[i];
                if (!s) continue;
                const r = await engine.parseTemplate(compiled, JSON.stringify({ Default_Input: s.text }), null, null, null, true);
                const inputs = (r && r.sourceMap && r.sourceMap.Inputs) || {};
                const seen = new Map();
                // (A row the engine reads with a value under another
                // column's header, auditFamily's: in doubt as well.)
                const raws = String(s.text).split('\n').map(x => x.replace(/\r+$/, ''));
                const off = auditsOf.get(i) || new Set();
                Object.values(inputs).forEach(inp => (inp.Lines || []).forEach(L => {
                    const n = L.LineNumber + 1;
                    if (!off.has(n)) return;
                    if ((L.Matches || []).some(m => offColumn(m, raws, L.LineNumber, doubts.auditHeads || new Map()))) lines.push(n);
                }));
                // (A stray row of a numbered "|" table's width, or one
                // that lacks its leading or trailing "|": in doubt when a
                // match reads values from it but not each cell whole, as
                // an info line that keeps "up" as text and loses it,
                // #965 items 10, 12, 14.)
                const whole = wholesOf.get(i) || new Set();
                Object.values(inputs).forEach(inp => (inp.Lines || []).forEach(L => {
                    const n = L.LineNumber + 1;
                    if (!whole.has(n)) return;
                    if ((L.Matches || []).some(m => !readWhole(m, raws[L.LineNumber]))) lines.push(n);
                }));
                // (A row some lines of its group read off its rule's
                // columns and some don't, ruleDoubts': in doubt when the
                // match the engine took reads it so, its values counted
                // run by run, #999 review r999b.)
                const rd = ruledOf.get(i) || new Map();
                Object.values(inputs).forEach(inp => (inp.Lines || []).forEach(L => {
                    const n = L.LineNumber + 1;
                    const ds = rd.get(n);
                    if (ds && (L.Matches || []).some(m => ds.some(d => d.bad.includes(ruledSig(m, raws[L.LineNumber], d.runs))))) lines.push(n);
                }));
                // (A match that captures nothing, a void group's, reads no
                // value: the line is ignored, not guessed.)
                Object.values(inputs).forEach(inp => (inp.Lines || []).forEach(L => {
                    const reads = (L.Matches || []).filter(m => Object.keys(m.Variables || {}).length > 0);
                    // (A row every match reads with each value checked
                    // under its column's header, as Generate pinned it,
                    // is read by position: no guess, #838.)
                    if (reads.length && !reads.every(m => checkedRead(m, tplLines, pins))) seen.set(L.LineNumber + 1, reads);
                }));
                const read = lines.filter(n => seen.has(n)).sort((a, b) => a - b);
                if (read.length) {
                    out.push({
                        rule: 'position-doubt',
                        message: 'a template line reads a table row whose columns can\'t be told apart by position (a value that ran into the next column, or a cell off its column): its values would be a guess, so the row must be left unmatched',
                        sample: s.name,
                        lines: read,
                    });
                }
            }
        } catch (err) {
            // (A template that doesn't compile or parse fails gate 1 anyway;
            // samples the heuristic can't read have no rows in doubt.)
        }
        return out;
    }

    async function checkCandidate(engine, source, template, opts = {}) {
        const generator = opts.generator || 'model';
        if (!GENERATORS.has(generator)) {
            throw new Error(`a candidate's generator is heuristic, model or hybrid, not ${JSON.stringify(generator)}: candidates are checked as generated templates`);
        }
        const base = { template, generator, error: '', gate1: { passed: false, failures: [] }, gate2: null, failures: [], warnings: [], samples: [], unmatched: 0, capturedDigitTokens: 0, groups: countGroups(template) };
        let src;
        try {
            src = await resolveSource(engine, source);
        } catch (err) {
            return Object.assign(base, { error: String(err && err.message || err) });
        }
        if (src.samples.length === 0) {
            return Object.assign(base, { error: 'no samples to check the template against' });
        }
        let allowlistVersion = opts.allowlistVersion;
        if (!allowlistVersion) {
            try {
                allowlistVersion = await latestAllowlistVersion(engine);
            } catch (err) {
                return Object.assign(base, { error: String(err.message || err) });
            }
        }
        base.allowlistVersion = allowlistVersion;
        const files = scratchFiles(src, template, { generator, allowlistVersion });
        const dir = src.dir || SCRATCH.dir;
        const res = await engine.engineCheck(files, dir);
        if (res.error || !res.result) {
            const problems = (res.problems || []).map(p => `${p.path}: ${p.message}`).join('; ');
            return Object.assign(base, { error: [res.error || 'the engine gave no result', problems].filter(Boolean).join(': ') });
        }
        const r = res.result;
        const parserLevel = r.failures || [];
        const g1 = parserLevel.filter(f => GATE1_RULES.has(f.rule));
        const g2 = parserLevel.filter(f => GATE2_RULES.has(f.rule));
        const other = parserLevel.filter(f => !GATE1_RULES.has(f.rule) && !GATE2_RULES.has(f.rule));
        let hasGate2 = src.schema != null || g2.length > 0;
        const perSample = [];
        for (const s of r.samples || []) {
            const s1 = (s.gate1 && s.gate1.failures) || [];
            const s2 = (s.gate2 && s.gate2.failures) || [];
            g1.push(...s1);
            g2.push(...s2);
            if (s.gate2) hasGate2 = true;
            const unmatchedLines = s1.filter(f => f.rule === 'unmatched-line').reduce((a, f) => a.concat(f.lines || []), []);
            perSample.push({
                sample: s.sample, unmatched: unmatchedLines.length, unmatchedLines,
                gate1Passed: null,
                gate2Passed: s.gate2 ? s2.length === 0 : null, output: null,
            });
        }
        // Each sample's output, from the engine's parse of it.
        const byName = new Map(src.samples.map(s => [s.name, s]));
        for (const ps of perSample) {
            const s = byName.get(ps.sample);
            if (!s) continue;
            const p = await engine.engineParse(files, dir, s.name, s.text, s.expect_empty);
            if (p.result && p.result.output !== undefined) {
                ps.output = p.result.output;
                base.capturedDigitTokens += digitTokens(p.result.output);
            }
        }
        // A heuristic template must read no row in doubt (#513).
        if (generator === 'heuristic') g1.push(...(await positionFailures(engine, src.samples, template, !!opts.keyValue)));
        const parserGate1 = parserLevel.filter(f => GATE1_RULES.has(f.rule)).length === 0;
        perSample.forEach(ps => {
            ps.gate1Passed = parserGate1 && !g1.some(f => f.sample === ps.sample);
            // No output (the template doesn't compile, or the parse failed):
            // nothing matched, so every non-blank line counts as unmatched.
            const s = byName.get(ps.sample);
            if (ps.output === null && s) {
                ps.unmatchedLines = splitLines(s.text).map((l, i) => (l.trim() ? i + 1 : 0)).filter(Boolean);
                ps.unmatched = ps.unmatchedLines.length;
            }
        });
        return Object.assign(base, {
            allowlistVersion: r.allowlist_version || allowlistVersion,
            gate1: { passed: g1.length === 0, failures: g1 },
            gate2: hasGate2 ? { passed: g2.length === 0, failures: g2 } : null,
            failures: g1.concat(g2, other),
            warnings: r.warnings || [],
            samples: perSample,
            unmatched: perSample.reduce((n, s) => n + s.unmatched, 0),
        });
    }

    /**
     * failsToCompile reports whether a checked candidate's template doesn't
     * compile (a gate 1 "compile" failure). Its unmatched count is then
     * every line, which says nothing about the template (#604).
     */
    function failsToCompile(r) {
        return !!r && !r.error && !!r.gate1 && (r.gate1.failures || []).some(f => f.rule === 'compile');
    }

    /**
     * rankCandidates orders checked candidates best first: gate 1 passed;
     * then fewer unmatched lines; then more digit-bearing tokens captured;
     * then fewer groups. Ties keep the input order (heuristic, model,
     * hybrid). A template that doesn't compile comes after every one that
     * does, and a candidate the engine couldn't check (or the model
     * couldn't produce) comes last.
     */
    function rankCandidates(results) {
        const key = r => [
            r.error ? 3 : failsToCompile(r) ? 2 : r.gate1 && r.gate1.passed ? 0 : 1,
            r.error ? Infinity : r.unmatched || 0,
            -(r.capturedDigitTokens || 0),
            r.groups === undefined ? countGroups(r.template || '') : r.groups,
        ];
        return results.map((r, i) => ({ r, i, k: key(r) })).sort((a, b) => {
            for (let j = 0; j < a.k.length; j++) {
                if (a.k[j] !== b.k[j]) return a.k[j] < b.k[j] ? -1 : 1;
            }
            return a.i - b.i;
        }).map(x => x.r);
    }

    // ------------------------------------------------------------ prompts

    const SYSTEM = `You write TTP (Template Text Parser) templates that turn network device CLI output into structured data.

TEMPLATE RULES (a template that breaks one is rejected)
- Use only <group> tags (attributes name, void="" and method="table"). No <vars>, <macro>, <lookup>, <input>, <output>. Every template line is inside a group. One <doc> of plain-text notes may come first, before every group; it changes nothing.
- Copy a data line from the input: keep the fixed words, replace each changing value with {{ name }}. Leading spaces must match the input exactly; runs of spaces between words match any amount of space.
- {{ name }} matches one word. Patterns: DIGIT, WORD, IP, IPV6, PREFIX, PREFIXV6, MAC, ORPHRASE (one or more words), PHRASE, ROW, re("regex"). Types: to_int, to_float. Collecting: joinmatches, to_list.
- Every word holding a digit on a data line must be inside a {{ variable }}. Never write a number into the template as fixed text.
- A line may not capture only ORPHRASE/PHRASE/ROW: it needs a fixed word (two or more letters) or another variable. Never use _line_.
- Headers, separators and banners go in one group with void="": header and banner lines copied word for word ending in {{ _start_ }}; separator lines as {{ ignore("-+") }} for each run of dashes (or "=+").
- If a data line could also match a header line, add exclude("<a header word>") to the data line's first variable. Prefer typed patterns (DIGIT, IP, MAC, re("\\\\S*\\\\d\\\\S*")) that a header can't match.
- No other filters or rewriting (no replace, resub, set, contains, equal). No "|" inside re(): it ends the function.
- A repeating line goes in a list group: <group name="items*">. The group's first line starts each record. In an indented block, the first line is the start ("interface {{ name }}") and the indented lines follow it.
- Lowercase snake_case names. Don't invent fields that are not in the input.
- Output ONLY the template inside one \`\`\`ttp code block. No explanation.`;

    /** Few-shot examples: documentation IPs, invented hosts, allowlist-compliant templates that pass gate 1. */
    const FEWSHOT = [
        {
            input: `Port      Name               Status       Vlan  Duplex  Speed Type
--------  -----------------  -----------  ----  ------  ----- ---------
Gi1/0/1   uplink to core     connected    trunk   full   1000 10/100/1000BaseTX
Gi1/0/2   printer            notconnect   10      auto   auto 10/100/1000BaseTX
Gi1/0/3   ap-lobby           connected    20      full    100 10/100/1000BaseTX`,
            template: `<group void="">
Port Name Status Vlan Duplex Speed Type {{ _start_ }}
{{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }} {{ ignore("-+") }}
</group>
<group name="ports*">
{{ port | re("\\\\S*\\\\d\\\\S*") }} {{ name | ORPHRASE }} {{ status }} {{ vlan }} {{ duplex }} {{ speed }} {{ type | re("\\\\S*\\\\d\\\\S*") }}
</group>`,
        },
        {
            input: `interface Loopback0
 description router id
 ip address 192.0.2.1 255.255.255.255
!
interface GigabitEthernet0/0/0
 description uplink to lab-core-01
 ip address 198.51.100.1 255.255.255.252
 mtu 9000
!
System uptime: 65 days
Total memory : 16384 MB`,
            template: `<group void="">
! {{ _start_ }}
</group>
<group name="interfaces*">
interface {{ interface }}
 description {{ description | ORPHRASE }}
 ip address {{ ip | IP }} {{ netmask | IP }}
 mtu {{ mtu | DIGIT | to_int }}
</group>
<group name="system">
System uptime: {{ uptime_days | DIGIT | to_int }} days
Total memory : {{ total_memory_mb | DIGIT | to_int }} MB
</group>`,
        },
    ];

    function fence(s, lang = '') {
        return '```' + lang + '\n' + s + '\n```';
    }

    function head(text, maxLines) {
        const lines = splitLines(text);
        return lines.length > maxLines ? lines.slice(0, maxLines).join('\n') + `\n... (${lines.length - maxLines} more lines)` : lines.join('\n');
    }

    /**
     * buildMessages is the chat prompt for a model: the system rules, the
     * few-shot examples, then the samples (each cut to its first
     * opts.maxLines lines, at most opts.maxSamples of them; gate 1 still
     * checks every sample in full).
     * opts: {command, referenceDoc (text), maxDocChars, draft (a template to
     * improve: the hybrid candidate), previous: {template, feedback} (a
     * refine round), fewShot (default true), maxLines (40), maxSamples (3)}.
     * @returns {Array<{role: string, content: string}>}
     */
    function buildMessages(samples, opts = {}) {
        const list = normalizeSamples(samples);
        const maxLines = opts.maxLines || 40;
        const maxSamples = opts.maxSamples || 3;
        const msgs = [{ role: 'system', content: SYSTEM }];
        if (opts.fewShot !== false) {
            FEWSHOT.forEach(ex => {
                msgs.push({ role: 'user', content: 'Write a TTP template for this CLI output:\n' + fence(ex.input) });
                msgs.push({ role: 'assistant', content: fence(ex.template, 'ttp') });
            });
        }
        let user = opts.command ? `CLI command: ${opts.command}\n` : '';
        if (opts.referenceDoc) {
            const max = opts.maxDocChars || 4000;
            const doc = String(opts.referenceDoc);
            user += 'Vendor documentation for this command (excerpt):\n' + fence(doc.length > max ? doc.slice(0, max) + '\n...' : doc) + '\n';
        }
        const shown = list.slice(0, maxSamples);
        if (shown.length <= 1) {
            user += 'Write a TTP template for this CLI output:\n' + fence(head(shown[0] ? shown[0].text : '', maxLines));
        } else {
            user += `Write one TTP template that parses each of these ${shown.length} outputs of the same command:\n` +
                shown.map((s, i) => `Output ${i + 1}:\n` + fence(head(s.text, maxLines))).join('\n');
        }
        // A template's <doc> of notes never goes into a prompt (#581): it
        // costs the samples' room, and the model would copy its stamp.
        if (opts.draft) {
            user += '\n\nStart from this draft template and improve it (keep what already works):\n' + fence(stripDoc(opts.draft), 'ttp');
        }
        if (opts.previous) {
            user += '\n\nYour previous template was:\n' + fence(stripDoc(opts.previous.template), 'ttp') +
                '\n\nProblems with it:\n' + opts.previous.feedback + '\n\nWrite a corrected, complete template.';
        }
        msgs.push({ role: 'user', content: user });
        return msgs;
    }

    const RULE_TEXT = {
        'compile': 'The template does not compile',
        'parse': 'Parsing failed',
        'unmatched-line': 'No template line matches this line (ignore headers with a void group)',
        'ignore-outside-void': 'ignore() is only allowed in a void group',
        'ignore-pattern': 'A void group line may hold only literal words, {{ _start_ }} and ignore("-+")-style separators',
        'catch-all': 'This line captures only ORPHRASE/PHRASE/ROW-like text with no fixed word to anchor it',
        'uncaptured-digits': 'A word with a digit is not inside a variable (a fixed word with a letter, like 802.1P, may be literal text if its line matches it on two or more sample lines)',
        'outside-group': 'This template line is outside any group',
        'double-match': 'This line is matched by two template lines (add exclude("<header word>") or a typed pattern)',
        'dropped-match': 'This line matched but its values never reach the output (a repeated line needs its own list group)',
        'merge-dropped': 'A "**" path merged this record into one dict that already had a different value here, so this line\'s value is dropped (end the path in "*" or give each record its own key)',
        'merge-overwritten': 'Another record of a "_" path merged into the same dict and replaced this line\'s value with a different one (give the group a name other than "_", such as one ending in "*", so each record keeps its values)',
        'merge-with-last': 'A later line of a parent group matched again after one of that group\'s child groups, so TTP merged its record into the dict holding this line\'s value and replaced it with a different one (capture the later line under another name or in a group of its own)',
        'allowlist': 'The template uses a feature generated templates may not use',
        'input-routing': 'Remove input=: this template reads one command\'s output, so no group routes to a named input',
    };

    /**
     * buildFeedback is the refine message for a model: the current gate 1
     * failures (rule, sample line text, template line) and the person's
     * note. opts: {samples ([{name, text}], to quote the failing lines),
     * maxItems (default 12)}. Returns "" when there's nothing to say.
     * @returns {string}
     */
    function buildFeedback(gate1Failures, userNote, opts = {}) {
        const failures = gate1Failures || [];
        const maxItems = opts.maxItems || 12;
        const texts = new Map(normalizeSamples(opts.samples || []).map(s => [s.name, splitLines(s.text)]));
        (opts.samples || []).forEach(s => {
            if (s && s.name && !texts.has(s.name)) texts.set(s.name, splitLines(String(s.text || '')));
        });
        const out = [];
        failures.slice(0, maxItems).forEach(f => {
            let line = `- ${RULE_TEXT[f.rule] || f.rule}: ${f.message}`;
            if (f.template_line) line += `\n    template line ${f.template_line}: ${f.template_text || ''}`;
            const lines = texts.get(f.sample);
            if (lines && f.lines && f.lines.length) {
                f.lines.slice(0, 3).forEach(n => {
                    if (lines[n - 1] !== undefined) line += `\n    ${f.sample} line ${n}: ${lines[n - 1]}`;
                });
            }
            out.push(line);
        });
        if (failures.length > maxItems) out.push(`- ... and ${failures.length - maxItems} more failures`);
        if (userNote && String(userNote).trim()) out.push('- The user says: ' + String(userNote).trim());
        return out.join('\n');
    }

    /**
     * extractTemplate takes a model's reply and returns the template: the
     * first fenced block holding a <group> (else the first fenced block),
     * with reasoning (<think>...</think>) dropped. An unterminated fence (the
     * model hit its token limit) still gives what it wrote.
     */
    function extractTemplate(text) {
        let t = String(text || '').replace(/<think>[\s\S]*?(<\/think>|$)/g, '');
        const fences = [...t.matchAll(/```[^\n`]*\n([\s\S]*?)```/g)].map(m => m[1]);
        if (fences.length) {
            t = fences.find(f => /<group[\s>]/.test(f)) || fences[0];
        } else {
            t = t.replace(/^[\s\S]*?```[^\n`]*\n/, '');
        }
        return t.replace(/\s+$/, '') + '\n';
    }

    /**
     * @typedef {object} ModelRunner
     * A model behind the Generate panel. js/generate-webllm.js has the
     * WebLLM one; tests use a fake.
     * @property {string} modelId
     * @property {string} [modelVersion]
     * @property {(progress?: (p: {progress: number, text: string}) => void) => Promise<void>} load
     *   Download (or open from cache) and start the model.
     * @property {number|null} [contextTokens]
     *   The context window the loaded model has, in tokens (prompt and
     *   reply together), as it actually loaded (the WebLLM runner: the
     *   window it asked for, its fallback, or with none asked for the model
     *   record's own). The Generate panel fits prompts and reply budgets to
     *   it, and names it. A runner that leaves it null or absent is taken to
     *   have 4096 (MODEL.fallbackContextTokens in js/generate-panel.js), a
     *   window every model offered can hold: report the real one.
     * @property {{wanted: number, reason: string}|null} [contextFallback]
     *   Optional: set when the runner asked for a larger window and loaded
     *   with contextTokens instead; reason is why (the panel shows it).
     * @property {(messages: Array<{role: string, content: string}>, opts?: {signal?: AbortSignal, onFinish?: (f: {finishReason: string|null, usage: object|null}) => void, maxTokens?: number}) => Promise<string>} generate
     *   The model's reply. Rejects with an AbortError when signal aborts.
     *   onFinish (optional) gets why the reply ended: finishReason "length"
     *   means it was cut off (at maxTokens, or at the context window's end).
     *   A runner may never call it. maxTokens (optional) is this reply's
     *   token budget; the panel always gives one (#607), sized to the job,
     *   and a runner without it uses its own default.
     * @property {(text: string) => Promise<number>} [countTokens]
     *   Optional: text's token count by the model's own tokenizer.
     * @property {string} [label]
     *   Optional: what made a candidate, for its name ("ollama:
     *   qwen2.5-coder:14b" gives "model (ollama: qwen2.5-coder:14b)").
     *   js/generate-openai.js sets it; WebLLM's candidates stay "model".
     * @property {boolean} [leavesMachine]
     *   Optional: true when the model runs on another machine, so the
     *   samples leave this one: the panel runs the sample guard first
     *   (offMachineCheck in js/generate-panel.js, #608). host names it.
     * @property {() => Promise<object|null>} [refresh]
     *   Optional: called before each run, before the guard. A model server
     *   checks what may have changed since it connected (an Ollama model
     *   that now forwards elsewhere sets leavesMachine); rejecting stops the
     *   run before anything is sent.
     * @property {() => Promise<void>} unload
     */

    /** isModelRunner reports whether r has the ModelRunner methods. */
    function isModelRunner(r) {
        return !!r && ['load', 'generate', 'unload'].every(m => typeof r[m] === 'function');
    }

    /**
     * modelCandidate asks a runner for a template: the prompt from
     * buildMessages(samples, opts), the reply, and the template extracted
     * from it. The runner must be loaded.
     * @returns {Promise<{template: string, reply: string, messages: Array}>}
     */
    async function modelCandidate(runner, samples, opts = {}) {
        if (!isModelRunner(runner)) throw new TypeError('not a ModelRunner');
        const messages = buildMessages(samples, opts);
        const reply = await runner.generate(messages, { signal: opts.signal });
        return { template: extractTemplate(reply), reply, messages };
    }

    // ---------------------------------------------------------- provenance

    const GENERATORS = new Set(['heuristic', 'model', 'hybrid']);

    /**
     * buildProvenance is a generated parser's provenance, with the fields
     * docs/PARSER_LIBRARY.md gives manifest.yaml: {generator, model_id,
     * model_version, generator_version, allowlist_version, reference_doc}.
     * opts: {generator ('heuristic', 'model' or 'hybrid'), runner (a
     * ModelRunner: its modelId and modelVersion), modelId, modelVersion,
     * generatorVersion (default GENERATOR_VERSION), allowlistVersion (from
     * the candidate's check), referenceDoc: {name, hash: 'sha256:<hex>'}}.
     * A heuristic candidate has no model fields. Empty fields are left out.
     *
     * The editor's save (LibrarySteps.saveGenerated → library.SaveGenerated)
     * records all of it, after checking it: the generator, the model's ids,
     * the allowlist version and the reference doc's name and hash.
     */
    function buildProvenance(opts = {}) {
        const generator = opts.generator || 'model';
        if (!GENERATORS.has(generator)) throw new Error(`generator must be heuristic, model or hybrid, not ${JSON.stringify(generator)}`);
        const p = { generator };
        if (generator !== 'heuristic') {
            const modelId = opts.modelId || (opts.runner && opts.runner.modelId);
            const modelVersion = opts.modelVersion || (opts.runner && opts.runner.modelVersion);
            if (modelId) p.model_id = modelId;
            if (modelVersion) p.model_version = modelVersion;
        }
        p.generator_version = opts.generatorVersion || GENERATOR_VERSION;
        if (opts.allowlistVersion) p.allowlist_version = opts.allowlistVersion;
        if (opts.referenceDoc) {
            const { name, hash } = opts.referenceDoc;
            if (!name || !/^sha256:[0-9a-f]{64}$/.test(hash || '')) throw new Error('reference_doc needs a name and a hash sha256:<64 hex digits> (referenceDocHash)');
            p.reference_doc = { name, hash };
        }
        return p;
    }

    /** referenceDocHash is "sha256:<hex>" of a reference doc's text (never its text). */
    async function referenceDocHash(text) {
        const subtle = (typeof crypto !== 'undefined' && crypto.subtle) || (typeof require === 'function' && require('node:crypto').webcrypto.subtle);
        const buf = await subtle.digest('SHA-256', typeof text === 'string' ? enc(text) : text);
        return 'sha256:' + [...new Uint8Array(buf)].map(b => b.toString(16).padStart(2, '0')).join('');
    }

    const api = {
        literalKeyText,
        stripDoc,
        stripHeuristicDoc,
        GENERATOR_VERSION,
        GATE1_RULES,
        GATE2_RULES,
        SYSTEM,
        FEWSHOT,
        normalizeSamples,
        heuristicTemplate,
        heuristicCandidate,
        positionDoubts,
        checkCandidate,
        latestAllowlistVersion,
        resolveSource,
        scratchFiles,
        SCRATCH,
        rankCandidates,
        failsToCompile,
        countGroups,
        digitTokens,
        buildMessages,
        buildFeedback,
        extractTemplate,
        isModelRunner,
        modelCandidate,
        buildProvenance,
        referenceDocHash,
        // For tests only.
        _internal: { lastTabReading: () => lastTabReading, heuristicBefore, nearSynonyms, plural, simMatch, wordShape, notWordsRegex, resolveDoubles, charShape, narrowLine, valueTokens, tokensOf, counterNames, markSequence, lineInfo, legendPairs, isLegendLine, markLegends, legendTables, alignSets },
    };
    if (typeof module !== 'undefined' && module.exports) {
        module.exports = api;
    } else {
        root.GenerateCore = api;
    }
})(typeof window !== 'undefined' ? window : this);
