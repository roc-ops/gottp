/**
 * WASM Bridge for GoTTP
 * Loads and initializes the Go WebAssembly module
 */

// MODULE_STEPS are the engine steps that check parsers and so take the
// module folder a person loaded, for the parsers bound to a standard YANG
// model (#633).
const MODULE_STEPS = new Set(['engineApprove', 'engineApproveTemplate', 'engineExportBundle']);

// MODULE_FILE_RE is a standard module's file name: <module>@<revision>.yang.
const MODULE_FILE_RE = /^[A-Za-z_][A-Za-z0-9_.-]*@[0-9]{4}-[0-9]{2}-[0-9]{2}\.yang$/;

function sameBytes(a, b) {
    if (a.length !== b.length) {
        return false;
    }
    for (let i = 0; i < a.length; i++) {
        if (a[i] !== b[i]) {
            return false;
        }
    }
    return true;
}

class GottpWasmBridge {
    /**
     * buildStamp is the editor's build stamp: the v parameter of a script
     * URL (index.html loads every script and stylesheet with ?v=<stamp>,
     * the commit a deploy is built from), or '' when it has none.
     */
    static buildStamp(src) {
        const m = /[?&]v=([^&#]*)/.exec(src || '');
        return m ? decodeURIComponent(m[1]) : '';
    }

    /**
     * stamped is url with the build stamp, so a browser holding files of an
     * earlier deploy in its cache fetches this deploy's (a cached old
     * module with a new one fails to start).
     */
    static stamped(url, stamp) {
        return stamp ? `${url}${url.includes('?') ? '&' : '?'}v=${encodeURIComponent(stamp)}` : url;
    }

    constructor() {
        // The stamp of the build this script is from (its own URL's).
        this.build = typeof document !== 'undefined' && document.currentScript
            ? GottpWasmBridge.buildStamp(document.currentScript.src)
            : '';
        this.go = null;
        this.gottp = null;
        this.initialized = false;
        this.initPromise = null;
        // A module folder a person loaded for the parsers bound to a
        // standard YANG model ("<module>@<revision>.yang" → Uint8Array):
        // held in memory only, passed to every check, never saved.
        this.modules = null;
    }

    /**
     * setModules holds a module folder in memory for the checks of parsers
     * bound to a standard YANG model (#633); null or {} forgets it. It is
     * never written anywhere: the engine reads it after the library's own
     * yang/ folder, and only a copy with the pinned sha256 is used.
     */
    setModules(files) {
        this.modules = files && Object.keys(files).length ? files : null;
    }

    /**
     * moduleFolder turns the files of a folder a person picked
     * ([{path, name, bytes}]) into a module folder: its
     * <module>@<revision>.yang files by name. Two files of one name with
     * different content (in subfolders) are an error naming both paths,
     * never last-wins. {files, error}.
     */
    static moduleFolder(entries) {
        const files = {};
        const from = {};
        for (const e of entries || []) {
            if (!MODULE_FILE_RE.test(e.name)) {
                continue;
            }
            const prev = files[e.name];
            if (prev && !sameBytes(prev, e.bytes)) {
                return { files: null, error: `${from[e.name]} and ${e.path} are both ${e.name}, with different content: a module folder holds one copy of each module revision. Remove one, or load a folder that holds only the copy to check against` };
            }
            files[e.name] = e.bytes;
            from[e.name] = from[e.name] || e.path;
        }
        return { files, error: '' };
    }

    /** moduleNames lists the loaded module folder's files, sorted. */
    moduleNames() {
        return this.modules ? Object.keys(this.modules).sort() : [];
    }

    /**
     * Initialize the WASM module
     */
    async init() {
        if (this.initPromise) {
            return this.initPromise;
        }

        this.initPromise = (async () => {
            try {
                // Load wasm_exec.js
                if (typeof Go === 'undefined') {
                    try {
                        await this.loadScript(GottpWasmBridge.stamped('wasm_exec.js', this.build));
                    } catch (error) {
                        throw new Error('Failed to load wasm_exec.js: it is a build product, not committed. Run "make -C editor build" from the repository root to generate it.');
                    }
                }

                // Load WASM module
                let wasmResponse;
                try {
                    wasmResponse = await fetch(GottpWasmBridge.stamped('gottp.wasm', this.build));
                    if (!wasmResponse.ok) {
                        throw new Error(`Failed to load gottp.wasm: ${wasmResponse.status} ${wasmResponse.statusText}`);
                    }
                } catch (error) {
                    throw new Error('Failed to load gottp.wasm: it is a build product, not committed. Run "make -C editor build" from the repository root to generate it.');
                }
                const wasmBytes = await wasmResponse.arrayBuffer();

                // Initialize Go runtime
                this.go = new Go();
                const result = await WebAssembly.instantiate(wasmBytes, this.go.importObject);
                
                // Run Go program in a separate goroutine
                this.go.run(result.instance);

                // Wait for gottp to be available
                await this.waitForGottp();

                this.initialized = true;
                console.log('GoTTP WASM module initialized');
            } catch (error) {
                console.error('Failed to initialize WASM module:', error);
                throw error;
            }
        })();

        return this.initPromise;
    }

    /**
     * Load a script dynamically
     */
    loadScript(src) {
        return new Promise((resolve, reject) => {
            const script = document.createElement('script');
            script.src = src;
            script.onload = resolve;
            script.onerror = reject;
            document.head.appendChild(script);
        });
    }

    /**
     * Wait for gottp global to be available
     */
    waitForGottp(maxAttempts = 100, delay = 50) {
        return new Promise((resolve, reject) => {
            let attempts = 0;
            const check = () => {
                if (window.gottp) {
                    this.gottp = window.gottp;
                    resolve();
                } else if (attempts < maxAttempts) {
                    attempts++;
                    setTimeout(check, delay);
                } else {
                    reject(new Error('gottp global not available after initialization'));
                }
            };
            check();
        });
    }

    /**
     * Compile a TTP template
     * Returns both the compiled JSON and cache key for faster parsing
     */
    async compileTemplate(templateText) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.compileTemplate(templateText);
            const resultObj = this.jsValueToObject(result);
            
            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            // Return both JSON and cache key, plus warnings
            let warnings = [];
            if (resultObj.warnings) {
                // Check if it's already an array (from jsValueToObject conversion)
                if (Array.isArray(resultObj.warnings)) {
                    warnings = resultObj.warnings;
                } else if (typeof resultObj.warnings === 'string') {
                    // It's a JSON string, parse it
                    try {
                        warnings = JSON.parse(resultObj.warnings);
                    } catch (e) {
                        // If parsing fails, ignore warnings
                    }
                }
            }
            
            return {
                compiledJSON: resultObj.result,
                cacheKey: resultObj.cacheKey || templateText,
                warnings: warnings
            };
        } catch (error) {
            throw new Error(`Template compilation failed: ${error.message}`);
        }
    }

    /**
     * Compile a TTP template with compile-time options
     * Supports pre-registered function sets via options.functionSet name
     * @param {string} templateText - The TTP template text
     * @param {object|null} options - Compile options (optional). Supports { functionSet: "name" }
     * @returns {Promise<{compiledJSON: string, cacheKey: string, warnings: Array}>}
     */
    async compileTemplateWithOptions(templateText, options = null) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const optionsJSON = options ? JSON.stringify(options) : 'null';
            const result = this.gottp.compileTemplateWithOptions(templateText, optionsJSON);
            const resultObj = this.jsValueToObject(result);

            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            // Parse warnings
            let warnings = [];
            if (resultObj.warnings) {
                if (Array.isArray(resultObj.warnings)) {
                    warnings = resultObj.warnings;
                } else if (typeof resultObj.warnings === 'string') {
                    try {
                        warnings = JSON.parse(resultObj.warnings);
                    } catch (e) {
                        // If parsing fails, ignore warnings
                    }
                }
            }

            return {
                compiledJSON: resultObj.result,
                cacheKey: resultObj.cacheKey || templateText,
                warnings: warnings
            };
        } catch (error) {
            throw new Error(`Template compilation with options failed: ${error.message}`);
        }
    }

    /**
     * List all registered function set names
     * @returns {Promise<Array<string>>} Array of registered function set names
     */
    async listFunctionSets() {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.listFunctionSets();
            const resultObj = this.jsValueToObject(result);

            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return JSON.parse(resultObj.result);
        } catch (error) {
            throw new Error(`Listing function sets failed: ${error.message}`);
        }
    }

    /**
     * Parse input data using a compiled template
     * @param {string|object} compiledTemplate - Compiled template JSON string or object with {compiledJSON, cacheKey}
     * @param {string} inputsJSON - Inputs JSON
     * @param {string|null} varsJSON - Variables JSON (optional)
     * @param {string|null} yangModulesJSON - YANG modules JSON (optional)
     * @param {string|null} cacheKey - Cache key for faster lookup (optional)
     * @param {boolean} enableSourceMap - Enable source map collection (optional)
     * @param {string|null} lookupsJSON - Lookups JSON (optional, map of named lookup tables)
     * @returns {Promise<{data: *, validationResults: *, sourceMap: *}>}
     */
    async parseTemplate(compiledTemplate, inputsJSON, varsJSON = null, yangModulesJSON = null, cacheKey = null, enableSourceMap = false, lookupsJSON = null) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            // Handle both old format (string) and new format (object with cacheKey)
            let compiledTemplateJSON;
            let templateCacheKey = cacheKey;
            
            if (typeof compiledTemplate === 'string') {
                compiledTemplateJSON = compiledTemplate;
            } else if (compiledTemplate && compiledTemplate.compiledJSON) {
                compiledTemplateJSON = compiledTemplate.compiledJSON;
                templateCacheKey = compiledTemplate.cacheKey || templateCacheKey;
            } else {
                compiledTemplateJSON = compiledTemplate;
            }

            const varsJSONStr = varsJSON || 'null';
            const yangModulesJSONStr = yangModulesJSON || 'null';
            const cacheKeyStr = templateCacheKey || 'null';
            const enableSourceMapStr = enableSourceMap ? 'true' : 'null';
            
            const lookupsJSONStr = lookupsJSON || 'null';

            const result = this.gottp.parseTemplate(
                compiledTemplateJSON,
                inputsJSON,
                varsJSONStr,
                yangModulesJSONStr,
                cacheKeyStr,
                enableSourceMapStr,
                lookupsJSONStr
            );
            const resultObj = this.jsValueToObject(result);
            
            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            const data = JSON.parse(resultObj.result);
            const validationResults = resultObj.validationResults 
                ? JSON.parse(resultObj.validationResults) 
                : {};
            const sourceMap = resultObj.sourceMap 
                ? JSON.parse(resultObj.sourceMap) 
                : null;
            // For a template with child <template>s, the children's names
            // in result order: a source map match's Template is one, and
            // its index is the child's item in the results (#301).
            if (sourceMap && resultObj.templateNames) {
                sourceMap.TemplateNames = JSON.parse(resultObj.templateNames);
            }

            return {
                data: data,
                validationResults: validationResults,
                sourceMap: sourceMap
            };
        } catch (error) {
            throw new Error(`Template parsing failed: ${error.message}`);
        }
    }

    /**
     * Load a YANG module from string content
     * @param {string} moduleName - Name of the YANG module
     * @param {string} moduleContent - YANG module content
     * @param {Object|null} loadedModules - Already-loaded modules (name -> content),
     *     used to resolve the module's imports (optional)
     * @returns {Promise<string>} JSON string of YANGModules structure
     * @throws {Error} if the module has a syntax error or unresolved import
     */
    async loadYANGModule(moduleName, moduleContent, loadedModules = null) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const loadedJSON = loadedModules ? JSON.stringify(loadedModules) : 'null';
            const result = this.gottp.loadYANGModule(moduleName, moduleContent, loadedJSON);
            const resultObj = this.jsValueToObject(result);
            
            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return resultObj.result;
        } catch (error) {
            throw new Error(`YANG module loading failed: ${error.message}`);
        }
    }

    /**
     * yangTree builds the RFC 8340 tree of a YANG module for the YANG
     * viewer (#870), as `gottp yang tree` does. modules is an object of
     * module name or file name (<module>@<revision>.yang) → text: the
     * modules content imports and includes. Resolves to {text, tree};
     * rejects with the engine's error (a missing import, a parse error).
     */
    async yangTree(content, modules = null) {
        if (!this.initialized) {
            await this.init();
        }
        const r = JSON.parse(this.gottp.yangTree(String(content), modules ? JSON.stringify(modules) : ''));
        if (r.error) {
            throw new Error(r.error);
        }
        return r.result;
    }

    /**
     * yangBindings resolves a template's yang= paths over the YANG modules
     * list (module name → text) as the template's check does (#883).
     * Resolves to {bindings: {path: binding}, errors: {path: message}}; a
     * path gottp refuses (ambiguous, not found) is only in errors.
     */
    async yangBindings(paths, modules = null) {
        if (!this.initialized) {
            await this.init();
        }
        const r = JSON.parse(this.gottp.yangBindings(JSON.stringify(paths || []), modules ? JSON.stringify(modules) : ''));
        if (r.error) {
            throw new Error(r.error);
        }
        return r.result;
    }

    /**
     * Load a named lookup table from JSON data
     * @param {string} name - Name for the lookup table
     * @param {string} jsonData - JSON string of the lookup table (object of objects)
     * @returns {Promise<string>} JSON string of the lookup map (name -> table)
     */
    async loadLookupFromJSON(name, jsonData) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.loadLookupFromJSON(name, jsonData);
            const resultObj = this.jsValueToObject(result);

            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return resultObj.result;
        } catch (error) {
            throw new Error(`Lookup loading from JSON failed: ${error.message}`);
        }
    }

    /**
     * Load a named lookup table from YAML data
     * @param {string} name - Name for the lookup table
     * @param {string} yamlData - YAML string of the lookup table
     * @returns {Promise<string>} JSON string of the lookup map (name -> table)
     */
    async loadLookupFromYAML(name, yamlData) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.loadLookupFromYAML(name, yamlData);
            const resultObj = this.jsValueToObject(result);

            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return resultObj.result;
        } catch (error) {
            throw new Error(`Lookup loading from YAML failed: ${error.message}`);
        }
    }

    /**
     * Load a named lookup table from CSV data
     * @param {string} name - Name for the lookup table
     * @param {string} csvData - CSV string of the lookup table
     * @param {string} keyColumn - Column to use as lookup key (optional, defaults to first column)
     * @returns {Promise<string>} JSON string of the lookup map (name -> table)
     */
    async loadLookupFromCSV(name, csvData, keyColumn = '') {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.loadLookupFromCSV(name, csvData, keyColumn);
            const resultObj = this.jsValueToObject(result);

            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return resultObj.result;
        } catch (error) {
            throw new Error(`Lookup loading from CSV failed: ${error.message}`);
        }
    }

    /**
     * Load multiple named lookup tables from JSON data
     * @param {string} jsonData - JSON string containing multiple lookup tables (nested object)
     * @returns {Promise<string>} JSON string of the lookups map
     */
    async loadLookupsFromJSON(jsonData) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.loadLookupsFromJSON(jsonData);
            const resultObj = this.jsValueToObject(result);

            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return resultObj.result;
        } catch (error) {
            throw new Error(`Lookups loading from JSON failed: ${error.message}`);
        }
    }

    /**
     * Format data as JSON
     */
    /**
     * Offsets [start, end) of the short tag names' tags (<g>, </g>, <o/>)
     * that the parser reads as tags. Synchronous; [] before init.
     */
    shortTagSpans(templateText) {
        if (!this.initialized || !this.gottp.shortTagSpans) {
            return [];
        }
        try {
            const resultObj = this.jsValueToObject(this.gottp.shortTagSpans(templateText));
            return resultObj.error ? [] : JSON.parse(resultObj.result);
        } catch (error) {
            return [];
        }
    }

    /**
     * The template as Python TTP runs it (gottp export ttp): every
     * gottp-only column() and yang= removed. Resolves to { template,
     * warnings }, each warning { line, kind, name, values, message };
     * rejects with the engine's error.
     */
    async exportTTP(templateText) {
        if (!this.initialized) {
            await this.init();
        }
        const resultObj = this.jsValueToObject(this.gottp.exportTTP(templateText));
        if (resultObj.error) {
            throw new Error(resultObj.error);
        }
        return { template: resultObj.result, warnings: JSON.parse(resultObj.warnings) };
    }

    async formatJSON(dataJSON) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.formatJSON(dataJSON);
            const resultObj = this.jsValueToObject(result);
            
            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return resultObj.result;
        } catch (error) {
            throw new Error(`JSON formatting failed: ${error.message}`);
        }
    }

    /**
     * Format data as YAML
     */
    async formatYAML(dataJSON) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.formatYAML(dataJSON);
            const resultObj = this.jsValueToObject(result);
            
            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return resultObj.result;
        } catch (error) {
            throw new Error(`YAML formatting failed: ${error.message}`);
        }
    }

    /**
     * Format data as table (returns array of arrays)
     */
    async formatTable(dataJSON) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.formatTable(dataJSON);
            const resultObj = this.jsValueToObject(result);
            
            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return JSON.parse(resultObj.result);
        } catch (error) {
            throw new Error(`Table formatting failed: ${error.message}`);
        }
    }

    /**
     * Format data as CSV
     */
    async formatCSV(dataJSON) {
        if (!this.initialized) {
            await this.init();
        }

        try {
            const result = this.gottp.formatCSV(dataJSON);
            const resultObj = this.jsValueToObject(result);
            
            if (resultObj.error) {
                throw new Error(resultObj.error);
            }

            return resultObj.result;
        } catch (error) {
            throw new Error(`CSV formatting failed: ${error.message}`);
        }
    }

    /**
     * Parser library calls into the engine (Go package editor/wasm/bridge).
     * They keep no state between calls: each takes the files it needs as an
     * object of library-relative path → Uint8Array. The result is the
     * engine's own result, in its published format: the editor only shows
     * it and makes no pass or fail decision of its own.
     * @returns {Promise<{result: any, error: string, problems: Array}>}
     */
    async engineCall(name, ...args) {
        if (!this.initialized) {
            await this.init();
        }
        const out = JSON.parse(this.gottp[name](...args));
        return {
            result: out.result === undefined ? null : out.result,
            error: out.error || '',
            problems: out.problems || [],
        };
    }

    /**
     * engineView: the parser folders of the library's view (library.View):
     * each software version's parser put together in memory, at
     * <platform>/<software_version>/<command_stem>/. {files, error}.
     */
    async engineView(files) {
        if (!this.initialized) {
            await this.init();
        }
        return this.stepOut(this.gottp.engineView(files));
    }

    /**
     * engineWriteback: changes written to parser folders of the view, as
     * the library's own files to write (library.Writeback). {files, error,
     * result}. options ({new_number, command_wide}) are the person's answer
     * to a refusal the engine typed in result (kind 'shared-change' or
     * 'command-wide'); the editor passes them only from its own dialog.
     */
    async engineWriteback(files, changes, reads = [], options = {}) {
        if (!this.initialized) {
            await this.init();
        }
        return this.stepOut(this.gottp.engineWriteback(files, changes, JSON.stringify(reads), JSON.stringify(options), this.modules || undefined));
    }

    /** engineLoad: the library's identity, digest and parser tree. */
    engineLoad(files) {
        return this.engineCall('engineLoad', files);
    }

    /** engineTest: the test runner over the library (library.Test). */
    engineTest(files, options = {}) {
        return this.engineCall('engineTest', files, JSON.stringify(options), this.modules || undefined);
    }

    /**
     * engineYANGBindings: yangBindings for a library parser, over the
     * modules its gate 2 checks the bindings against. {result, error}.
     */
    engineYANGBindings(files, parserDir, paths) {
        return this.engineCall('engineYANGBindings', files, parserDir, JSON.stringify(paths || []), this.modules || undefined);
    }

    /** engineCheck: every test case of one parser ((*parser.Parser).Check). */
    engineCheck(files, parserDir) {
        return this.engineCall('engineCheck', files, parserDir, this.modules || undefined);
    }

    /** engineParse: gate 1 and gate 2 on one sample text ((*parser.Parser).Parse). */
    engineParse(files, parserDir, sampleName, sampleText, expectEmpty = false) {
        const text = sampleText instanceof Uint8Array ? sampleText : new TextEncoder().encode(sampleText);
        return this.engineCall('engineParse', files, parserDir, sampleName, text, !!expectEmpty, this.modules || undefined);
    }

    /**
     * engineParseInputs: gate 1 and gate 2 on a multi-input parser's set of
     * captures ((*parser.Parser).ParseInputs). inputs maps each declared
     * input's name to its capture (string or Uint8Array); expectEmptyInputs
     * lists the inputs whose capture legitimately has nothing to record.
     */
    engineParseInputs(files, parserDir, sampleName, inputs, expectEmptyInputs = []) {
        const enc = {};
        for (const [name, text] of Object.entries(inputs || {})) {
            enc[name] = text instanceof Uint8Array ? text : new TextEncoder().encode(text);
        }
        return this.engineCall('engineParseInputs', files, parserDir, sampleName, enc, JSON.stringify(expectEmptyInputs || []), this.modules || undefined);
    }

    /**
     * engineInferSchema: the schema inferrer ((*parser.Parser).InferSchema)
     * on one parser: {passed, module, namespace, schema, template, message,
     * failures}. It writes nothing.
     */
    engineInferSchema(files, parserDir, options = {}) {
        return this.engineCall('engineInferSchema', files, parserDir, JSON.stringify(options));
    }

    /**
     * engineImportZip reads a library zip through the engine's library
     * loader. files is null when nothing was imported.
     * @returns {Promise<{result, error, problems, files: Object|null}>}
     */
    async engineImportZip(bytes) {
        if (!this.initialized) {
            await this.init();
        }
        const out = this.gottp.engineImportZip(bytes);
        const resp = JSON.parse(out.response);
        return {
            result: resp.result === undefined ? null : resp.result,
            error: resp.error || '',
            problems: resp.problems || [],
            files: out.files || null,
        };
    }

    /**
     * engineStep calls a person step, guard or way out of the editor. The
     * response is the engine's; files are the files the step writes (path →
     * Uint8Array, for the editor to write through its store), data a file to
     * hand the person (a zip, failure reports), and secrets an
     * anonymization's originals and reverse mapping ({originals, mapping}),
     * which go only to the browser's key store.
     * @returns {Promise<{result, error, problems, files, data, secrets}>}
     */
    async engineStep(name, files, options = {}) {
        if (!this.initialized) {
            await this.init();
        }
        // The steps that check bound parsers get the loaded module folder.
        const out = MODULE_STEPS.has(name)
            ? this.gottp[name](files, JSON.stringify(options), this.modules || undefined)
            : this.gottp[name](files, JSON.stringify(options));
        return this.stepOut(out);
    }

    stepOut(out) {
        const resp = JSON.parse(out.response);
        let secrets = null;
        if (out.secrets) {
            secrets = { originals: out.secrets.originals || {}, mapping: JSON.parse(out.secrets.mapping || '[]') };
        }
        return {
            result: resp.result === undefined ? null : resp.result,
            error: resp.error || '',
            problems: resp.problems || [],
            files: out.files || null,
            data: out.data || null,
            secrets,
        };
    }

    /** engineApprove: library.Approve ({id, accepted, dry_run}). */
    engineApprove(files, options) {
        return this.engineStep('engineApprove', files, options);
    }

    /**
     * engineApproveTemplate: library.ApproveTemplate, every software
     * version that uses a template approved in one step ({template,
     * accepted, dry_run}).
     */
    engineApproveTemplate(files, options) {
        return this.engineStep('engineApproveTemplate', files, options);
    }

    /**
     * engineSampleHardware: the parser's (view) manifest with one sample's
     * hardware set ({parser, sample, hardware}), to save through Writeback.
     */
    engineSampleHardware(files, options) {
        return this.engineStep('engineSampleHardware', files, options);
    }

    /**
     * engineExportBundle: library.ExportBundle ({platforms, record, now?,
     * dry_run}); data is the bundle zip, files the publication records.
     */
    engineExportBundle(files, options) {
        return this.engineStep('engineExportBundle', files, options);
    }

    /** engineGuard: the sample guard (guard.Scan) over the files ({paths}). */
    engineGuard(files, options = {}) {
        return this.engineCall('engineGuard', files, JSON.stringify(options));
    }

    /** engineGuardAccept: guard.Accept ({file, value, kind, reason, by, at, scope}). */
    engineGuardAccept(files, options) {
        return this.engineStep('engineGuardAccept', files, options);
    }

    /** engineAnonymize: guard.Anonymize ({paths, key, by, at}). */
    engineAnonymize(files, options) {
        return this.engineStep('engineAnonymize', files, options);
    }

    /** engineZipExport: library.ExportZip ({key?, by, at}); data is the zip. */
    engineZipExport(files, options = {}) {
        return this.engineStep('engineZipExport', files, options);
    }

    /** engineExportReports: failure reports through the guard ({paths, key?, by, at}). */
    engineExportReports(files, options = {}) {
        return this.engineStep('engineExportReports', files, options);
    }

    /** engineSaveGenerated: library.SaveGenerated (the Generate panel's save). */
    engineSaveGenerated(files, options) {
        return this.engineStep('engineSaveGenerated', files, options);
    }

    /**
     * engineAddSample: library.AddSample, as gottp sample add ({parser,
     * name, text, software_version, version_source, evidence?,
     * expect_empty}); the result carries the guard's findings in the files.
     */
    engineAddSample(files, options) {
        return this.engineStep('engineAddSample', files, options);
    }

    /**
     * engineNewParser: library.NewParser, as gottp parser new ({platform,
     * software_version, command, template, created?, sample?}).
     */
    engineNewParser(files, options) {
        return this.engineStep('engineNewParser', files, options);
    }

    /** engineInit: a new library's files (library.Init, fresh id). */
    async engineInit(options) {
        if (!this.initialized) {
            await this.init();
        }
        return this.stepOut(this.gottp.engineInit(JSON.stringify(options)));
    }

    /** engineNewKey: a fresh anonymizer key, as hex. */
    async engineNewKey() {
        if (!this.initialized) {
            await this.init();
        }
        return this.stepOut({ response: this.gottp.engineNewKey() });
    }

    /** engineReadKey: a key file's key, as hex, or why it isn't one. */
    async engineReadKey(bytes) {
        if (!this.initialized) {
            await this.init();
        }
        return this.stepOut({ response: this.gottp.engineReadKey(bytes) });
    }

    /** engineKeyFile: a key's file contents, as gottp anonymize key export writes them. */
    async engineKeyFile(hexKey) {
        if (!this.initialized) {
            await this.init();
        }
        return this.stepOut(this.gottp.engineKeyFile(hexKey));
    }

    /**
     * Convert JS value to JavaScript object
     */
    jsValueToObject(jsValue) {
        if (!jsValue || typeof jsValue !== 'object') {
            return jsValue;
        }

        const obj = {};
        // Use Object.getOwnPropertyNames to get all properties, including non-enumerable ones
        const keys = Object.getOwnPropertyNames(jsValue);
        for (const key of keys) {
            // Skip internal properties
            if (key.startsWith('_') || key === 'constructor' || key === 'prototype') {
                continue;
            }
            const value = jsValue[key];
            if (value && typeof value === 'object' && value.constructor && value.constructor.name === 'Object') {
                obj[key] = this.jsValueToObject(value);
            } else if (value === null || value === undefined) {
                obj[key] = null;
            } else {
                obj[key] = value;
            }
        }
        return obj;
    }
}

// Create global instance
const wasmBridge = new GottpWasmBridge();

// Initialize on page load
window.addEventListener('DOMContentLoaded', async () => {
    try {
        await wasmBridge.init();
        // Hide loading screen and show app
        document.getElementById('loading-screen').style.display = 'none';
        document.getElementById('app').style.display = 'flex';
    } catch (error) {
        console.error('Failed to initialize WASM:', error);
        const loadingScreen = document.getElementById('loading-screen');
        loadingScreen.innerHTML = `
            <div class="loading-content">
                <p style="color: var(--error-color); font-size: 18px; font-weight: bold; margin-bottom: 20px;">
                    Failed to load GoTTP WebAssembly module
                </p>
                <p style="color: var(--text-secondary); margin: 10px 0;">
                    ${error.message}
                </p>
                <div style="margin-top: 30px; padding: 20px; background-color: var(--bg-secondary); border-radius: 4px; max-width: 600px;">
                    <p style="color: var(--text-primary); margin-bottom: 10px; font-weight: bold;">To fix this issue:</p>
                    <ol style="color: var(--text-secondary); text-align: left; margin-left: 20px;">
                        <li style="margin: 8px 0;">From the repository root, build the WASM module: <code style="background: var(--bg-primary); padding: 2px 6px; border-radius: 3px;">make -C editor build</code></li>
                        <li style="margin: 8px 0;">Refresh this page</li>
                    </ol>
                    <p style="color: var(--text-secondary); margin-top: 15px; font-size: 12px;">
                        <code style="background: var(--bg-primary); padding: 2px 6px; border-radius: 3px;">gottp.wasm</code> and <code style="background: var(--bg-primary); padding: 2px 6px; border-radius: 3px;">wasm_exec.js</code> are build products, not committed to the repository.
                    </p>
                </div>
            </div>
        `;
    }
});

