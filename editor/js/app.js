/**
 * GoTTP Editor - Main Application Logic
 */

class GottpEditor {
    constructor() {
        this.state = {
            template: '',
            inputs: { 'Default_Input': '' },
            variables: null,
            lookups: {},
            yangModules: {}, // name -> content
            compiledTemplate: null,
            templateCacheKey: null, // Cache key for faster template lookup
            lastResult: null,
            lastSourceMap: null, // Source map for visualization
            sourceMapDecorations: {}, // {[input]: {model, ids}}: the source map's decorations on each input's model
            outputSourceMapDecorations: [], // Monaco decoration IDs for source map (output)
            autoProcess: false, // Disabled by default to avoid issues with incomplete templates
            outputFormat: 'json',
            sourceMapsEnabled: true, // On by default (EditorShell.readEditorOptions)
            // Settings → Appearance → Theme: "system", "light" or "dark"
            // (js/theme.js), and the theme drawn ("light" or "dark").
            themePreference: 'system',
            // Settings → Generate → Explain generated templates (#562):
            // the heuristic writes a <doc> of notes about its choices.
            explainTemplates: true,
            // Settings → Browser agents (#609): the WebMCP tools, off by
            // default (js/webmcp.js).
            webmcpEnabled: false,
            theme: document.documentElement.dataset.theme === 'light' ? 'light' : 'dark',
            // The person's highlight colours, by theme: only the controls
            // they changed (HighlightColors.customColorsFromSaved).
            customColors: { dark: {}, light: {} },
            // Each control's colour and opacity (0-100) in the current
            // theme: its palette with customColors over it (applyTheme).
            // The palettes and the CSS each control owns are in
            // highlight-colors.js.
            sourceMapColors: null
        };
        this.state.sourceMapColors = HighlightColors.effectiveColors(this.state.customColors, this.state.theme);
        
        this.processDebounceTimer = null;
        this.processDebounceDelay = 500;

        // What the Problems tab lists comes from these (renderProblems).
        // library, compare and guard are library mode's, through its hooks.
        this.problemSources = {
            validationResults: null,
            sourceMap: null,
            inputs: null, // the inputs the source map is of (a copy, at parse time)
            inputOrder: null, // their order in the output (EditorInputs.engineInputOrder)
            sampleRuns: null, // each other sample of an input with several, parsed on its own (#585, parseOtherSamples)
            shownSamples: null, // {input: shown sample} for inputs with several samples, at parse time
            compileError: null,
            macroMarkers: [],
            libraryNote: null, // what the library verdict checks, when the Generate panel has another schema bound
            library: null,
            generate: null, // the Generate panel's failures (js/generate-panel.js failureRows)
            compare: null,
            compareNote: null,
            guard: null,
        };
        this.problems = [];
        this.libraryVerdict = null;
        this.problemDecorations = [];
        
        this.init();
    }
    
    init() {
        // Wait for Monaco to be ready
        this.waitForMonaco().then(() => {
            // Resizable, collapsible panes; sizes are remembered.
            this.layout = new EditorLayout.PaneLayout(document.getElementById('pane-area'));
            // Top bar, rail and side panels, command palette (js/shell.js).
            this.shell = new EditorShell.Shell(this);
            // The Output label shows on the Result tab only (#566).
            this.outputTabs = new EditorShell.OutputTabs(() => this.updateOutputLabel());
            // The Input pane's tabs: one per named input (js/inputs.js).
            this.inputTabs = new EditorInputs.InputTabs({
                container: document.getElementById('input-tabs'),
                sampleContainer: document.getElementById('input-samples'),
                editor: inputEditor,
                onChange: (inputs) => this.onInputsChanged(inputs),
                onSwitch: (name) => this.onInputSwitch(name),
                onSampleSwitch: (input, sample) => this.onSampleSwitch(input, sample),
                beforeSwitch: () => this.clearInputNavigation(),
                notify: (msg, type) => this.showNotification(msg, type),
                template: () => this.state.template,
            });
            this.loadWorkspaceFromStorage(); // Load options before setting up listeners
            this.setupEventListeners();
            this.setupKeyboardShortcuts();
            this.shell.restorePanel();
            // Library mode: with no library open it does nothing, and the
            // editor is the scratch pad.
            this.library = new LibraryMode(this);
            // The Generate panel (✨): templates from the inputs or samples.
            this.generate = new EditorGenerate.GeneratePanel(this);
            // Browser agents (#609): the WebMCP tools, when turned on.
            this.setupWebMCP();
            // The Problems tab and the status bar start empty.
            this.renderProblems();
            // Apply colors after everything is set up
            this.updateSourceMapColors();
            wasmBridge.init().then(() => this.updateShortTagHighlights(), () => {});
        });
    }

    // Highlights the short tag names (<g>, </g>, <o/>, ...) the parser reads
    // as tags. The Monarch grammar can't: a short name is a tag only when
    // all of them in the template nest, else it is text.
    updateShortTagHighlights() {
        const model = templateEditor && templateEditor.getModel();
        if (!model) {
            return;
        }
        const decorations = wasmBridge.shortTagSpans(model.getValue()).map(([start, end]) => {
            const from = model.getPositionAt(start);
            const to = model.getPositionAt(end);
            return {
                range: new monaco.Range(from.lineNumber, from.column, to.lineNumber, to.column),
                options: { inlineClassName: 'ttp-short-tag' }
            };
        });
        this.shortTagDecorations = templateEditor.deltaDecorations(this.shortTagDecorations || [], decorations);
    }
    
    async waitForMonaco() {
        while (!inputEditor || !templateEditor) {
            await new Promise(resolve => setTimeout(resolve, 100));
        }
    }
    
    setupEventListeners() {
        // Menu buttons
        document.getElementById('process-button').addEventListener('click', () => this.process());
        document.getElementById('download-button').addEventListener('click', () => this.download());
        document.getElementById('status-problems').addEventListener('click', () => this.showProblems());
        document.getElementById('status-verdict').addEventListener('click', () => this.showProblems());
        document.getElementById('auto-process').addEventListener('change', (e) => {
            this.state.autoProcess = e.target.checked;
        });
        document.getElementById('output-format').addEventListener('change', (e) => {
            this.state.outputFormat = e.target.value;
            if (this.state.lastResult) {
                this.displayOutput(this.state.lastResult);
            }
        });
        
        // Menu dropdowns
        this.setupMenuDropdowns();
        
        // Editor change listeners
        inputEditor.onDidChangeModelContent(() => {
            this.onInputChange();
        });
        
        templateEditor.onDidChangeModelContent(() => {
            this.onTemplateChange();
        });
        
        // Word wrap toggle listeners
        document.getElementById('input-word-wrap').addEventListener('change', (e) => {
            this.toggleWordWrap('input', e.target.checked);
        });
        
        document.getElementById('template-word-wrap').addEventListener('change', (e) => {
            this.toggleWordWrap('template', e.target.checked);
        });
        
        document.getElementById('output-word-wrap').addEventListener('change', (e) => {
            this.toggleWordWrap('output', e.target.checked);
        });
        
        // Modal close buttons
        document.querySelectorAll('.modal-close').forEach(btn => {
            btn.addEventListener('click', (e) => {
                const modalId = e.target.getAttribute('data-modal');
                this.closeModal(modalId);
            });
        });
        
        // Click outside modal to close
        document.querySelectorAll('.modal').forEach(modal => {
            modal.addEventListener('click', (e) => {
                if (e.target === modal) {
                    this.closeModal(modal.id);
                }
            });
        });
        
        // File menu: the menu's links run the app's actions.
        const fileItem = (id, fn) => document.getElementById(id).addEventListener('click', (e) => {
            e.preventDefault();
            this.shell.closeMenus();
            fn();
        });
        fileItem('clear-all-btn', () => this.clearAll());
        fileItem('load-example-btn', () => this.showExampleModal());
        
        // Context panel: variables
        document.getElementById('save-variables-btn').addEventListener('click', () => this.saveVariables());
        document.getElementById('clear-variables-btn').addEventListener('click', () => {
            document.getElementById('variables-editor').value = '';
            this.state.variables = null;
            this.saveStateToStorage();
            this.showNotification('Variables cleared', 'success');
        });

        // YANG module handlers
        this.setupYANGModuleHandlers();

        // Lookup table handlers
        this.setupLookupHandlers();
        
        fileItem('export-btn', () => this.exportConfig());
        fileItem('export-ttp-btn', () => this.exportTTP());
        fileItem('import-btn', () => this.importConfig());
        fileItem('save-workspace-btn', () => this.saveWorkspace());
        fileItem('load-workspace-btn', () => this.loadWorkspace());
        fileItem('manage-workspaces-btn', () => this.showWorkspaceManageModal());
        
        this.setupOptionsHandlers();
    }
    
    setupMenuDropdowns() {
        // Add click handlers for menu buttons to toggle dropdowns
        const menuButtons = [
            'file-menu-btn'
        ];
        
        menuButtons.forEach(btnId => {
            const btn = document.getElementById(btnId);
            if (btn) {
                btn.addEventListener('click', (e) => {
                    e.stopPropagation();
                    const menuItem = btn.closest('.menu-item');
                    const dropdown = menuItem?.querySelector('.dropdown-menu');
                    
                    // Close all other dropdowns
                    document.querySelectorAll('.menu-item > .dropdown-menu').forEach(menu => {
                        if (menu !== dropdown) {
                            menu.style.display = 'none';
                        }
                    });
                    
                    // Toggle this dropdown
                    if (dropdown) {
                        const isVisible = dropdown.style.display === 'block';
                        dropdown.style.display = isVisible ? 'none' : 'block';
                    }
                });
            }
        });
        
        // Close dropdowns when clicking outside
        document.addEventListener('click', (e) => {
            if (!e.target.closest('.menu-item')) {
                document.querySelectorAll('.menu-item > .dropdown-menu').forEach(menu => {
                    menu.style.display = 'none';
                });
            }
        });
        
        // Prevent dropdown from closing when clicking inside it
        // Use event delegation to handle dynamically added menus
        document.addEventListener('click', (e) => {
            if (e.target.closest('.dropdown-menu')) {
                e.stopPropagation();
            }
        });
    }
    
    onInputChange() {
        const value = inputEditor.getValue();
        this.state.inputs[this.inputTabs.activeKey()] = value;
        // An edit since a move into samples: Undo would lose it, so it goes.
        this.forgetSampleMove();
        this.saveStateToStorage();
        clearTimeout(this.inputHintTimer);
        this.inputHintTimer = setTimeout(() => this.updateInputViews(), 400);
        if (this.library) {
            this.library.onEditorChange('input');
        }
        
        if (this.state.autoProcess) {
            this.debounceProcess();
        }
    }
    
    /**
     * setInputs replaces the scratch pad's inputs (a workspace, an import,
     * an example, Clear all). With a library open the tabs are its samples,
     * so, as before the tabs, the shown sample gets Default_Input's text.
     */
    setInputs(inputs, active, inputSamples) {
        const map = EditorInputs.normalizeSavedInputs(inputs);
        if (this.inputTabs.isCaptureMode()) {
            // A multi-input parser's set is open: the text goes in the
            // shown capture, and the set's other captures stay.
            inputEditor.setValue(map[EditorInputs.DEFAULT_INPUT] || Object.values(map)[0] || '');
            this.updateStatusBar();
            return;
        }
        if (this.inputTabs.isSampleMode()) {
            inputEditor.setValue(map[EditorInputs.DEFAULT_INPUT] || '');
            this.state.inputs = map;
            this.updateStatusBar();
            return;
        }
        // The old models go, and their decorations with them.
        this.clearInputNavigation();
        this.clearInputDecorations();
        this.forgetSampleMove();
        this.inputTabs.setInputs(map, active, inputSamples);
        this.state.inputs = this.inputTabs.values();
        this.updateStatusBar();
    }

    /**
     * savedInputs is the scratch pad's inputs as a workspace keeps them
     * (#585, EditorSamples.savedFromSets): {inputs, inputSamples?}, inputs
     * being each input's shown sample, so a page from before sample sets
     * still opens it. With a library open, the tabs are its samples:
     * state.inputs, as before.
     */
    savedInputs() {
        if (!this.inputTabs || this.inputTabs.isSampleMode() || typeof EditorSamples === 'undefined') {
            return { inputs: this.state.inputs };
        }
        return EditorSamples.savedFromSets(this.inputTabs.sampleSets());
    }

    /**
     * onSampleSwitch: another sample of an input is shown (#585). Its
     * output is its own, so, as a library sample's, it is parsed when
     * there is a template to parse it with.
     */
    onSampleSwitch(input, sample) {
        this.state.inputs = this.inputTabs.values();
        this.saveStateToStorage();
        this.buildInputNavigation();
        this.updateInputViews();
        if (this.state.template.trim().length >= 3) {
            this.process();
        }
    }

    /** A tab action (add, rename, duplicate, load, delete) changed the inputs. */
    onInputsChanged(inputs) {
        // The decorations stay on their models (a renamed input keeps its
        // model) until the next parse clears them. An input the last parse
        // had is gone (renamed or removed): its output, Problems and the
        // Output label's item are stale, so they go (#566 review).
        const parsed = this.problemSources.inputs;
        const runs = this.problemSources.sampleRuns || [];
        const gone = (parsed && Object.keys(parsed).some(n => !Object.prototype.hasOwnProperty.call(inputs || {}, n)))
            || runs.some(r => !this.inputTabs.hasSample(r.input, r.sample))
            || Object.entries(this.problemSources.shownSamples || {}).some(([i, smp]) => !this.inputTabs.hasSample(i, smp));
        if (gone) {
            this.clearResults();
        }
        if (!this.movingIntoSamples) {
            this.forgetSampleMove();
        }
        this.state.inputs = inputs;
        this.saveStateToStorage();
        this.updateStatusBar();
        if (this.generate) {
            this.generate.onInputsEdited();
        }
        if (this.state.autoProcess) {
            this.debounceProcess();
        }
    }

    /** Another input tab is shown: the source-map navigation follows it. */
    onInputSwitch(name) {
        this.saveStateToStorage();
        this.buildInputNavigation();
        this.updateInputViews();
    }

    /**
     * refreshInputView redraws the shown input's source-map decorations
     * and navigation from the last parse, with no new parse: library mode
     * calls it when it shows another capture of a multi-input parser's
     * set, which the last parse already covered.
     */
    refreshInputView() {
        this.updateInputViews();
        this.clearInputNavigation();
        if (this.state.sourceMapsEnabled && this.state.lastSourceMap) {
            this.visualizeSourceMap(this.state.lastSourceMap);
        } else {
            this.buildInputNavigation();
        }
    }

    /**
     * buildInputNavigation builds the source map's navigation data for the
     * shown input (monaco-config.js).
     */
    buildInputNavigation() {
        if (typeof buildSourceMapNavigationData !== 'function') {
            return;
        }
        const sm = this.state.sourceMapsEnabled ? this.state.lastSourceMap : null;
        const name = this.inputTabs.activeKey();
        buildSourceMapNavigationData(sm || null, name, this.inputOrdinal(name));
    }

    /**
     * The input's item in the output's outer array: its place in the order
     * the engine parsed the inputs in (EditorInputs.engineInputOrder), or
     * null with one input.
     */
    inputOrdinal(name) {
        const order = this.problemSources.inputOrder || [];
        const i = order.indexOf(name);
        return order.length > 1 && i >= 0 ? i : null;
    }

    /** clearInputDecorations drops the source map's decorations from every input model. */
    clearInputDecorations() {
        const recs = this.state.sourceMapDecorations;
        if (recs && typeof recs === 'object') {
            for (const r of Object.values(recs)) {
                if (r && r.model && !r.model.isDisposed() && typeof clearSourceMapDecorations === 'function') {
                    clearSourceMapDecorations(r.ids, r.model);
                }
            }
        }
        this.state.sourceMapDecorations = {};
    }

    /** clearInputNavigation drops the hover and click highlights in the input editor. */
    clearInputNavigation() {
        if (typeof inputEditor === 'undefined' || !inputEditor || typeof window === 'undefined') {
            return;
        }
        for (const list of [window.currentInputClickDecorations, window.currentInputHoverDecorations]) {
            if (Array.isArray(list) && list.length > 0) {
                inputEditor.deltaDecorations(list, []);
                list.length = 0;
            }
        }
    }

    onTemplateChange() {
        const value = templateEditor.getValue();
        this.state.template = value;
        this.state.compiledTemplate = null; // Invalidate compiled template
        this.state.templateCacheKey = null;
        this.updateShortTagHighlights();
        clearTemplateErrors();
        // Clear YANG validation markers
        if (templateEditor) {
            const model = templateEditor.getModel();
            monaco.editor.setModelMarkers(model, 'yang-validation', []);
        }
        this.saveStateToStorage();
        if (this.library) {
            this.library.onEditorChange('template');
        }
        
        if (this.state.autoProcess) {
            this.debounceProcess();
        }
    }
    
    debounceProcess() {
        if (this.processDebounceTimer) {
            clearTimeout(this.processDebounceTimer);
        }
        
        this.processDebounceTimer = setTimeout(() => {
            this.process();
        }, this.processDebounceDelay);
    }
    
    async process() {
        const template = this.state.template.trim();
        
        if (!template) {
            this.showNotification('Template is empty', 'warning');
            return;
        }
        
        // Skip processing if template is too short (likely incomplete)
        if (template.length < 3) {
            return;
        }
        
        // Clear stats initially
        this.updateOutputStats(null, null);
        this.problemSources.compileError = null;
        
        try {
            let compileTime = null;
            let executionTime = null;
            
            // Compile template if needed (always compile to check for warnings)
            if (!this.state.compiledTemplate || this.state.templateCacheKey !== this.state.template) {
                this.showNotification('Compiling template...', 'info');
                try {
                    const compileStart = performance.now();
                    const compileResult = await wasmBridge.compileTemplate(this.state.template);
                    compileTime = performance.now() - compileStart;
                    
                    // Store both JSON and cache key for faster parsing
                    this.state.compiledTemplate = compileResult.compiledJSON || compileResult;
                    this.state.templateCacheKey = compileResult.cacheKey || this.state.template;
                    
                    // Display compilation warnings if any
                    if (compileResult.warnings && compileResult.warnings.length > 0) {
                        const warningsText = compileResult.warnings.join('\n');
                        this.showNotification(`Compilation warnings:\n${warningsText}`, 'warning');
                        
                        // Set Monaco editor markers for macro warnings
                        const markers = this.setMacroWarnings(compileResult.warnings);
                        this.problemSources.macroMarkers = markers.map(m => ({ line: m.startLineNumber, message: m.message }));
                    } else {
                        // Clear macro warning markers if no warnings
                        this.clearMacroWarnings();
                        this.problemSources.macroMarkers = [];
                    }
                } catch (compileError) {
                    // Clear compiled template on error so we retry next time
                    this.state.compiledTemplate = null;
                    this.state.templateCacheKey = null;
                    // Clear macro warnings on error
                    this.clearMacroWarnings();
                    this.problemSources.macroMarkers = [];
                    throw compileError;
                }
            }
            
            // Prepare inputs
            const inputsJSON = JSON.stringify(this.state.inputs);
            const varsJSON = this.state.variables ? JSON.stringify(this.state.variables) : null;

            // Prepare YANG modules JSON
            let yangModulesJSON = null;
            if (Object.keys(this.state.yangModules).length > 0) {
                yangModulesJSON = JSON.stringify({
                    Modules: this.state.yangModules
                });
            }

            // Prepare lookups JSON
            let lookupsJSON = null;
            if (this.state.lookups && Object.keys(this.state.lookups).length > 0) {
                lookupsJSON = JSON.stringify(this.state.lookups);
            }

            // Parse (pass cache key for faster execution, enable source map if enabled in options)
            const parseStart = performance.now();
            const parseResult = await wasmBridge.parseTemplate(
                this.state.compiledTemplate,
                inputsJSON,
                varsJSON,
                yangModulesJSON,
                this.state.templateCacheKey || this.state.template,
                this.state.sourceMapsEnabled, // Use state setting
                lookupsJSON
            );
            executionTime = performance.now() - parseStart;
            
            this.state.lastResult = parseResult.data;
            this.state.lastSourceMap = parseResult.sourceMap;
            // With a library open, the engine's verdict is the YANG check
            // (library mode's Problems rows), as for the template markers.
            this.problemSources.validationResults = (this.library && this.library.isOpen()) ? null : (parseResult.validationResults || null);
            this.problemSources.sourceMap = parseResult.sourceMap || null;
            // The source map is of these inputs: edits made since don't move its lines.
            this.problemSources.inputs = JSON.parse(inputsJSON);
            // The output has one outer item per input, in this order.
            this.problemSources.inputOrder = EditorInputs.engineInputOrder(this.state.compiledTemplate, Object.keys(this.problemSources.inputs));
            // Each other sample of an input with several (#585), parsed on
            // its own: its own output and problems.
            const samples = await this.parseOtherSamples(this.problemSources.inputs, varsJSON, yangModulesJSON, lookupsJSON);
            this.problemSources.sampleRuns = samples.runs;
            this.problemSources.shownSamples = samples.shown;
            this.problemSources.inputLabels = this.problemInputLabels(this.problemSources.inputs);
            
            this.displayOutput(parseResult.data);
            this.updateOutputStats(compileTime, executionTime);
            
            // Display validation errors if any. With a library open, the
            // verdict (YANG warnings included) is the engine's, shown by
            // library mode, so the scratch pad's own YANG markers stay off.
            if (this.library && this.library.isOpen()) {
                this.displayValidationErrors(null);
            } else {
                this.displayValidationErrors(parseResult.validationResults);
            }
            
            // Visualize source map if available
            if (parseResult.sourceMap) {
                this.visualizeSourceMap(parseResult.sourceMap);
            } else {
                // No source map: no decorations, navigation or tab counts.
                this.clearInputDecorations();
                this.buildInputNavigation();
                this.inputTabs.setCounts({});
            }
            
            this.showNotification('Template processed successfully', 'success');
            this.renderProblems();
            
        } catch (error) {
            this.showNotification(`Processing failed: ${error.message}`, 'error');
            this.displayError(error.message);
            this.updateOutputStats(null, null);
            
            // Clear source map decorations and tab counts on error
            this.clearInputDecorations();
            this.inputTabs.setCounts({});
            
            // Try to parse error for line numbers
            const errorMatch = error.message.match(/line (\d+)/i);
            if (errorMatch) {
                const line = parseInt(errorMatch[1]);
                setTemplateErrors([{
                    line: line,
                    column: 1,
                    message: error.message
                }]);
            }
            this.problemSources.compileError = error.message;
            this.problemSources.validationResults = null;
            this.problemSources.sourceMap = null;
            this.problemSources.inputs = null;
            this.problemSources.inputOrder = null;
            this.problemSources.sampleRuns = null;
            this.problemSources.shownSamples = null;
            this.problemSources.inputLabels = null;
            this.renderProblems();
        }
    }

    /**
     * parseOtherSamples parses, on its own, each sample of a scratch input
     * with several that the Input pane doesn't show (#585): the input's
     * text is that sample's, the other inputs' their shown samples', so
     * the template routes it as it routes the shown one. Its output and
     * source map are its own; Problems lists its rows under its sample
     * (EditorProblems.sampleRunProblems), and its sample tab shows its
     * unmatched lines. shown is {input: shown sample} for each input with
     * several samples. A library's samples are the library's to check.
     */
    async parseOtherSamples(inputs, varsJSON, yangModulesJSON, lookupsJSON) {
        const runs = [];
        const shown = {};
        const tabs = this.inputTabs;
        if (!tabs || tabs.isSampleMode() || typeof tabs.sampleSets !== 'function') {
            return { runs, shown };
        }
        for (const [input, set] of Object.entries(tabs.sampleSets())) {
            if (set.samples.length < 2 || !Object.prototype.hasOwnProperty.call(inputs, input)) {
                continue;
            }
            shown[input] = set.samples[set.active].name;
            for (let i = 0; i < set.samples.length; i++) {
                if (i === set.active) {
                    continue;
                }
                const sample = set.samples[i];
                const these = Object.assign({}, inputs, { [input]: sample.text });
                const run = { input, sample: sample.name, inputs: these, sourceMap: null, output: null, validationResults: null, error: '' };
                try {
                    const r = await wasmBridge.parseTemplate(this.state.compiledTemplate, JSON.stringify(these), varsJSON, yangModulesJSON,
                        this.state.templateCacheKey || this.state.template, this.state.sourceMapsEnabled, lookupsJSON);
                    run.output = r.data;
                    run.sourceMap = r.sourceMap || null;
                    run.validationResults = r.validationResults || null;
                } catch (err) {
                    run.error = String((err && err.message) || err);
                }
                runs.push(run);
            }
        }
        return { runs, shown };
    }
    
    updateOutputStats(compileTime, executionTime) {
        const statsElement = document.getElementById('status-timing');
        if (!statsElement) return;
        
        if (compileTime === null && executionTime === null) {
            statsElement.textContent = '';
            return;
        }
        
        const parts = [];
        if (compileTime !== null) {
            parts.push(`compile: ${compileTime.toFixed(1)}ms`);
        }
        if (executionTime !== null) {
            parts.push(`execution: ${executionTime.toFixed(1)}ms`);
        }
        
        statsElement.textContent = parts.join(' • ');
    }
    
    async displayOutput(result) {
        const format = this.state.outputFormat;
        const outputEditor = getOutputEditor();
        const outputDiv = document.getElementById('output-display');
        
        // If output editor is not ready yet, wait for it
        if (!outputEditor) {
            // Fallback to innerHTML if Monaco isn't ready
            outputDiv.innerHTML = '<p>Loading editor...</p>';
            return;
        }
        
        try {
            const resultJSON = JSON.stringify(result);
            let formatted = '';
            let language = 'plaintext';
            
            switch (format) {
                case 'json':
                    formatted = await wasmBridge.formatJSON(resultJSON);
                    language = 'json';
                    break;
                case 'yaml':
                    formatted = await wasmBridge.formatYAML(resultJSON);
                    language = 'yaml';
                    break;
                case 'table':
                    const table = await wasmBridge.formatTable(resultJSON);
                    // For table format, hide Monaco editor and show HTML table
                    if (outputEditor) {
                        const editorNode = outputEditor.getDomNode();
                        editorNode.style.display = 'none';
                        // Store editor node reference so we can restore it
                        if (!editorNode.dataset.monacoEditor) {
                            editorNode.dataset.monacoEditor = 'true';
                        }
                    }
                    // Create a wrapper to hold both editor and table
                    let tableWrapper = outputDiv.querySelector('.table-wrapper');
                    if (!tableWrapper) {
                        tableWrapper = document.createElement('div');
                        tableWrapper.className = 'table-wrapper';
                        outputDiv.appendChild(tableWrapper);
                    }
                    tableWrapper.replaceChildren(this.formatTableAsDOM(table));
                    tableWrapper.style.display = 'block';
                    this.renderOutputMarkers();
                    return; // Exit early for table format
                case 'csv':
                    formatted = await wasmBridge.formatCSV(resultJSON);
                    language = 'plaintext';
                    break;
                default:
                    formatted = JSON.stringify(result, null, 2);
                    language = 'json';
            }
            
            // Show Monaco editor (in case it was hidden for table format)
            if (outputEditor) {
                outputEditor.getDomNode().style.display = 'block';
                // Hide table wrapper if it exists
                const tableWrapper = outputDiv.querySelector('.table-wrapper');
                if (tableWrapper) {
                    tableWrapper.style.display = 'none';
                }
            }
            
            // Update Monaco editor
            const model = outputEditor.getModel();
            if (model) {
                // Update language if changed
                monaco.editor.setModelLanguage(model, language);
                // Set value
                model.setValue(formatted);
                // Expand all regions by default for better visibility
                setTimeout(() => {
                    try {
                        outputEditor.getAction('editor.unfoldAll').run();
                    } catch (e) {
                        // Action might not be available, ignore
                    }
                    
                    // Apply source map decorations to output editor if available
                    if (this.state.lastSourceMap && typeof applySourceMapOutputDecorations === 'function') {
                        // Clear previous output decorations
                        if (this.state.outputSourceMapDecorations && this.state.outputSourceMapDecorations.length > 0) {
                            outputEditor.deltaDecorations(this.state.outputSourceMapDecorations, []);
                        }
                        const outputDecorations = applySourceMapOutputDecorations(this.state.lastSourceMap, result);
                        this.state.outputSourceMapDecorations = outputDecorations;
                    }
                    // Problems' markers on the output values (JSON and YAML).
                    this.renderOutputMarkers();
                }, 100);
            }
        } catch (error) {
            if (outputEditor) {
                outputEditor.getDomNode().style.display = 'block';
                const model = outputEditor.getModel();
                if (model) {
                    model.setValue(`Error formatting output: ${error.message}`);
                    monaco.editor.setModelLanguage(model, 'plaintext');
                }
            } else {
                const pre = document.createElement('pre');
                pre.className = 'error';
                pre.textContent = `Error formatting output: ${error.message}`;
                outputDiv.replaceChildren(pre);
            }
        }
    }
    
    // formatTableAsDOM builds the table output with DOM APIs: its headers
    // and cells are output text (a library's sample can hold anything).
    formatTableAsDOM(table) {
        if (!table || table.length === 0) {
            const p = document.createElement('p');
            p.textContent = 'No data to display';
            return p;
        }
        const cell = (tag, text, header) => {
            const c = document.createElement(tag);
            c.style.border = '1px solid var(--border-color)';
            c.style.padding = '8px';
            if (header) {
                c.style.textAlign = 'left';
                c.style.backgroundColor = 'var(--bg-secondary)';
            }
            c.textContent = text === undefined || text === null ? '' : String(text);
            return c;
        };
        const t = document.createElement('table');
        t.style.width = '100%';
        t.style.borderCollapse = 'collapse';
        const head = document.createElement('tr');
        head.append(...table[0].map(h => cell('th', h, true)));
        t.createTHead().append(head);
        const body = t.createTBody();
        for (let i = 1; i < table.length; i++) {
            const tr = document.createElement('tr');
            tr.append(...table[i].map(c => cell('td', c, false)));
            body.append(tr);
        }
        return t;
    }
    
    displayError(message) {
        const outputEditor = getOutputEditor();
        if (outputEditor) {
            const model = outputEditor.getModel();
            if (model) {
                model.setValue(`Error: ${message}`);
                monaco.editor.setModelLanguage(model, 'plaintext');
            }
        } else {
            const outputDiv = document.getElementById('output-display');
            const pre = document.createElement('pre');
            pre.className = 'error';
            pre.textContent = message;
            outputDiv.replaceChildren(pre);
        }
    }
    
    escapeHtml(text) {
        return SafeDOM.escapeHtml(text);
    }
    
    clearAll() {
        if (confirm('Clear all inputs, template, and output?')) {
            templateEditor.setValue('');
            
            // Clear output editor
            const outputEditor = getOutputEditor();
            if (outputEditor) {
                const model = outputEditor.getModel();
                if (model) {
                    model.setValue('');
                }
                outputEditor.getDomNode().style.display = 'block';
            } else {
                document.getElementById('output-display').innerHTML = '';
            }
            
            this.clearInputDecorations();
            this.state = {
                template: '',
                inputs: { 'Default_Input': '' },
                variables: null,
                lookups: {},
                compiledTemplate: null,
                templateCacheKey: null,
                lastResult: null,
                lastSourceMap: null,
                sourceMapDecorations: {},
                outputSourceMapDecorations: [],
                autoProcess: this.state.autoProcess,
                outputFormat: this.state.outputFormat,
                // Options and the YANG modules, not content: Clear all
                // keeps them (Process needs yangModules to be a map).
                yangModules: this.state.yangModules || {},
                sourceMapsEnabled: this.state.sourceMapsEnabled,
                themePreference: this.state.themePreference,
                explainTemplates: this.state.explainTemplates,
                webmcpEnabled: this.state.webmcpEnabled,
                theme: this.state.theme,
                customColors: this.state.customColors,
                sourceMapColors: this.state.sourceMapColors
            };
            // One empty Default_Input tab.
            this.setInputs({ [EditorInputs.DEFAULT_INPUT]: '' });
            this.clearParseProblems();
            this.renderProblems();
            
            if (typeof buildSourceMapNavigationData === 'function') {
                buildSourceMapNavigationData(null);
            }
            
            // Clear output source map decorations (reuse outputEditor from above)
            if (outputEditor && this.state.outputSourceMapDecorations && this.state.outputSourceMapDecorations.length > 0) {
                outputEditor.deltaDecorations(this.state.outputSourceMapDecorations, []);
            }
            clearTemplateErrors();
            this.saveStateToStorage();
            this.refreshContextPanel();
            this.showNotification('All cleared', 'success');
        }
    }
    
    // Modal Management
    showModal(modalId) {
        const modal = document.getElementById(modalId);
        if (modal) {
            modal.classList.add('active');
        }
    }
    
    closeModal(modalId) {
        const modal = document.getElementById(modalId);
        if (modal) {
            modal.classList.remove('active');
        }
    }
    
    // Examples
    showExampleModal() {
        const modal = document.getElementById('example-modal');
        const listDiv = document.getElementById('examples-list');
        
        listDiv.innerHTML = '';
        const examples = getAllExamples();
        
        Object.keys(examples).forEach(key => {
            const example = examples[key];
            const item = document.createElement('div');
            item.className = 'example-item';
            const h3 = document.createElement('h3');
            h3.textContent = example.name;
            const p = document.createElement('p');
            p.style.color = 'var(--text-secondary)';
            p.style.margin = '8px 0';
            p.textContent = example.description;
            const button = document.createElement('button');
            button.className = 'button-primary';
            button.dataset.example = key;
            button.textContent = 'Load';
            item.append(h3, p, button);
            
            button.addEventListener('click', () => {
                this.loadExample(key);
                this.closeModal('example-modal');
            });
            
            listDiv.appendChild(item);
        });
        
        this.showModal('example-modal');
    }
    
    loadExample(exampleKey) {
        const example = getExample(exampleKey);
        if (!example) return;
        
        // An example with several inputs has one tab each. With a library
        // open the shown sample gets the example's data, as before the tabs.
        this.setInputs(example.inputs && !this.inputTabs.isSampleMode() ? example.inputs : { [EditorInputs.DEFAULT_INPUT]: example.data });
        templateEditor.setValue(example.template);
        this.state.template = example.template;
        this.state.compiledTemplate = null;
        
        if (this.state.autoProcess) {
            this.process();
        }
        
        this.showNotification(`Loaded example: ${example.name}`, 'success');
    }
    
    // The rail opened a side panel: bring its contents up to date.
    onPanelOpen(id) {
        if (id === 'generate' && this.generate) {
            this.generate.render();
        } else if (id === 'context') {
            this.refreshContextPanel();
        } else if (id === 'settings') {
            const sourceMapsCheckbox = document.getElementById('source-maps-enabled');
            if (sourceMapsCheckbox) {
                sourceMapsCheckbox.checked = this.state.sourceMapsEnabled;
            }
        }
    }

    // The Context panel shows the current variables, lookup tables and
    // YANG modules.
    refreshContextPanel() {
        const editor = document.getElementById('variables-editor');
        editor.value = this.state.variables ? JSON.stringify(this.state.variables, null, 2) : '';
        this.updateLookupsList();
        this.updateYANGModulesList();
    }

    // Variables Management: the Context panel's Variables section.
    showVariablesModal() {
        this.shell.openSection('context', 'context-variables');
    }
    
    saveVariables() {
        const editor = document.getElementById('variables-editor');
        const value = editor.value.trim();
        
        if (!value) {
            this.state.variables = null;
            this.saveStateToStorage();
            this.showNotification('Variables cleared', 'success');
            return;
        }
        
        try {
            // Try to parse as JSON first
            this.state.variables = JSON.parse(value);
            this.saveStateToStorage();
            this.showNotification('Variables saved', 'success');
            
            if (this.state.autoProcess) {
                this.process();
            }
        } catch (error) {
            this.showNotification(`Invalid JSON: ${error.message}`, 'error');
        }
    }
    
    // Lookups Management
    showLookupsModal() {
        this.shell.openSection('context', 'context-lookups');
    }

    setupLookupHandlers() {
        // File input - support multiple files
        document.getElementById('lookup-file-input').addEventListener('change', (e) => {
            const files = Array.from(e.target.files);
            if (files.length === 0) return;

            files.forEach((file) => {
                this.loadLookupFromFile(file);
            });

            // Reset file input so same files can be selected again
            e.target.value = '';
        });

        // Load from file button
        document.getElementById('lookup-load-file-btn').addEventListener('click', () => {
            document.getElementById('lookup-file-input').click();
        });

        // Paste button toggle
        document.getElementById('lookup-paste-btn').addEventListener('click', () => {
            const container = document.getElementById('lookup-paste-container');
            container.style.display = container.style.display === 'none' ? 'block' : 'none';
        });

        // Format select - show/hide CSV key column field
        document.getElementById('lookup-paste-format').addEventListener('change', (e) => {
            const csvKeyCol = document.getElementById('lookup-csv-key-column');
            csvKeyCol.style.display = e.target.value === 'csv' ? 'block' : 'none';
        });

        // Paste load button
        document.getElementById('lookup-paste-load-btn').addEventListener('click', () => {
            this.loadLookupFromPaste();
        });
    }

    async loadLookupFromFile(file) {
        try {
            const content = await new Promise((resolve, reject) => {
                const reader = new FileReader();
                reader.onload = (e) => resolve(e.target.result);
                reader.onerror = () => reject(new Error(`Failed to read file: ${file.name}`));
                reader.readAsText(file);
            });

            const ext = file.name.split('.').pop().toLowerCase();
            const baseName = file.name.replace(/\.[^/.]+$/, '');
            let resultJSON;

            if (ext === 'json') {
                // Try multi-table first (loadLookupsFromJSON), fall back to single-table
                try {
                    resultJSON = await wasmBridge.loadLookupsFromJSON(content);
                } catch (multiErr) {
                    resultJSON = await wasmBridge.loadLookupFromJSON(baseName, content);
                }
            } else if (ext === 'yaml' || ext === 'yml') {
                resultJSON = await wasmBridge.loadLookupFromYAML(baseName, content);
            } else if (ext === 'csv') {
                resultJSON = await wasmBridge.loadLookupFromCSV(baseName, content, '');
            } else {
                this.showNotification(`Unsupported file format: .${ext}`, 'error');
                return;
            }

            const lookupData = JSON.parse(resultJSON);
            Object.assign(this.state.lookups, lookupData);
            this.updateLookupsList();
            this.saveStateToStorage();
            this.showNotification(`Lookup table loaded from ${file.name}`, 'success');
        } catch (error) {
            this.showNotification(`Failed to load lookup from ${file.name}: ${error.message}`, 'error');
        }
    }

    async loadLookupFromPaste() {
        const name = document.getElementById('lookup-paste-name').value.trim();
        const format = document.getElementById('lookup-paste-format').value;
        const content = document.getElementById('lookup-paste-content').value.trim();
        const keyColumn = document.getElementById('lookup-csv-key-column').value.trim();

        if (!name) {
            this.showNotification('Please enter a lookup table name', 'warning');
            return;
        }

        if (!content) {
            this.showNotification('Please paste lookup table content', 'warning');
            return;
        }

        try {
            let resultJSON;

            if (format === 'json') {
                // Try multi-table first, fall back to single-table
                try {
                    resultJSON = await wasmBridge.loadLookupsFromJSON(content);
                } catch (multiErr) {
                    resultJSON = await wasmBridge.loadLookupFromJSON(name, content);
                }
            } else if (format === 'yaml') {
                resultJSON = await wasmBridge.loadLookupFromYAML(name, content);
            } else if (format === 'csv') {
                resultJSON = await wasmBridge.loadLookupFromCSV(name, content, keyColumn);
            }

            const lookupData = JSON.parse(resultJSON);
            Object.assign(this.state.lookups, lookupData);
            this.updateLookupsList();
            this.saveStateToStorage();

            // Clear form
            document.getElementById('lookup-paste-name').value = '';
            document.getElementById('lookup-paste-content').value = '';
            document.getElementById('lookup-csv-key-column').value = '';
            document.getElementById('lookup-paste-container').style.display = 'none';

            this.showNotification(`Lookup table '${name}' loaded successfully`, 'success');
        } catch (error) {
            this.showNotification(`Failed to load lookup table: ${error.message}`, 'error');
        }
    }

    updateLookupsList() {
        const list = document.getElementById('lookups-list');
        const tableNames = Object.keys(this.state.lookups);

        SafeDOM.renderRemovableList(list, tableNames.map(name => {
            const table = this.state.lookups[name];
            const entryCount = table && typeof table === 'object' ? Object.keys(table).length : 0;
            return { name, detail: `${entryCount} ${entryCount === 1 ? 'entry' : 'entries'}` };
        }), name => this.removeLookup(name), 'No lookup tables loaded');
    }

    removeLookup(name) {
        delete this.state.lookups[name];
        this.updateLookupsList();
        this.saveStateToStorage();
        this.showNotification(`Lookup table '${name}' removed`, 'info');
    }

    // Custom Functions UI is intentionally not implemented.
    // The WASM bridge cannot support custom functions because Go closures
    // cannot be created from JavaScript at runtime in the syscall/js bridge.
    // Custom functions must be pre-registered on the Go side (see compileTemplateWithOptions
    // and the functionSet mechanism in wasm-bridge.js).

    // Export/Import

    /**
     * workspaceSnapshot is what Save workspace… stores and Export… writes:
     * the template, inputs, variables, lookups, YANG modules, source-map
     * setting, each theme's custom highlight colours (#573), read back at
     * optionsVersion (customColorsFromSaved), and word wrap. Load and
     * Import read it back the same way (applyWorkspace).
     */
    workspaceSnapshot() {
        return Object.assign({
            template: this.state.template,
        }, this.savedInputs(), {
            variables: this.state.variables,
            lookups: this.state.lookups,
            yangModules: this.state.yangModules,
            sourceMapsEnabled: this.state.sourceMapsEnabled,
            sourceMapColorsByTheme: this.state.customColors,
            optionsVersion: EditorShell.OPTIONS_VERSION,
            wordWrap: {
                input: localStorage.getItem('wordWrap_input') === 'on',
                template: localStorage.getItem('wordWrap_template') === 'on',
                output: localStorage.getItem('wordWrap_output') === 'on'
            }
        });
    }

    /** exportConfigData is the file Export… writes: a workspace snapshot. */
    exportConfigData() {
        return Object.assign(this.workspaceSnapshot(), { version: '1.0' });
    }

    exportConfig() {
        const config = this.exportConfigData();
        const blob = new Blob([JSON.stringify(config, null, 2)], { type: 'application/json' });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = 'gottp-config.json';
        a.click();
        URL.revokeObjectURL(url);
        
        this.showNotification('Configuration exported', 'success');
    }
    
    /**
     * exportTTP downloads the template as Python TTP runs it (gottp
     * export ttp) and shows what the export removed: each column() check
     * and yang= binding Python TTP won't run.
     */
    async exportTTP() {
        let res;
        try {
            res = await wasmBridge.exportTTP(templateEditor.getValue());
        } catch (error) {
            this.showNotification(`Python TTP export failed: ${error.message}`, 'error', 10000);
            return;
        }
        const blob = new Blob([res.template], { type: 'text/plain' });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = 'template-python-ttp.ttp';
        a.click();
        URL.revokeObjectURL(url);
        if (res.warnings.length === 0) {
            this.showNotification('Python TTP template exported', 'success');
            return;
        }
        const lines = res.warnings.map(w => EditorProblems.exportWarningText(w));
        this.showNotification(`Python TTP template exported, with ${res.warnings.length} ${res.warnings.length === 1 ? 'warning' : 'warnings'}:\n${lines.join('\n')}`, 'warning', 0);
    }

    importConfig() {
        const input = document.createElement('input');
        input.type = 'file';
        input.accept = '.json';
        
        input.onchange = (e) => {
            const file = e.target.files[0];
            if (!file) return;
            
            const reader = new FileReader();
            reader.onload = (e) => this.importConfigText(String(e.target.result));
            reader.readAsText(file);
        };
        
        input.click();
    }

    /**
     * importConfigText loads an exported file's text. It loads through
     * applyWorkspace, as Load workspace… does, so Export → Import gives
     * the state Save → Load gives (no YANG modules clears the loaded ones,
     * no template empties the template).
     */
    async importConfigText(text) {
        let config;
        try {
            config = JSON.parse(text);
            if (!config || typeof config !== 'object' || Array.isArray(config)) {
                throw new Error('not a gottp configuration');
            }
        } catch (error) {
            this.showNotification(`Import failed: ${error.message}`, 'error');
            return;
        }
        try {
            await this.applyWorkspace(config, 'Configuration imported');
        } catch (error) {
            this.showNotification(`Import failed: ${error.message}`, 'error');
        }
    }
    
    // Workspace Management
    saveWorkspace() {
        const name = prompt('Enter workspace name:');
        if (!name) return;
        
        const workspace = Object.assign({ name }, this.workspaceSnapshot(), { timestamp: new Date().toISOString() });
        
        const workspaces = this.getWorkspaces();
        workspaces[name] = workspace;
        localStorage.setItem('gottp_workspaces', JSON.stringify(workspaces));
        
        this.showNotification(`Workspace "${name}" saved`, 'success');
    }
    
    loadWorkspace() {
        const workspaces = this.getWorkspaces();
        const names = Object.keys(workspaces);
        
        if (names.length === 0) {
            this.showNotification('No saved workspaces', 'warning');
            return Promise.resolve();
        }
        
        const name = prompt(`Enter workspace name to load:\n\nAvailable: ${names.join(', ')}`);
        if (!name || !workspaces[name]) {
            return Promise.resolve();
        }
        return this.applyWorkspace(workspaces[name], `Workspace "${name}" loaded`);
    }
    
    showWorkspaceManageModal() {
        const modal = document.getElementById('workspace-manage-modal');
        const listDiv = document.getElementById('workspaces-list');
        
        listDiv.innerHTML = '';
        const workspaces = this.getWorkspaces();
        
        if (Object.keys(workspaces).length === 0) {
            listDiv.innerHTML = '<p style="color: var(--text-secondary);">No saved workspaces</p>';
        } else {
            Object.keys(workspaces).forEach(name => {
                const workspace = workspaces[name];
                const item = document.createElement('div');
                item.className = 'workspace-item';
                const row = document.createElement('div');
                row.style.display = 'flex';
                row.style.justifyContent = 'space-between';
                row.style.alignItems = 'center';
                const info = document.createElement('div');
                const strong = document.createElement('strong');
                strong.textContent = name;
                const when = document.createElement('p');
                when.style.color = 'var(--text-secondary)';
                when.style.fontSize = '12px';
                when.style.margin = '4px 0';
                when.textContent = new Date(workspace.timestamp).toLocaleString();
                info.append(strong, when);
                const actions = document.createElement('div');
                for (const [action, cls, text] of [['load', 'btn-edit', 'Load'], ['delete', 'btn-delete', 'Delete']]) {
                    const b = document.createElement('button');
                    b.className = `btn-small ${cls}`;
                    b.dataset.workspace = name;
                    b.dataset.action = action;
                    b.textContent = text;
                    actions.append(b);
                }
                row.append(info, actions);
                item.append(row);
                
                item.querySelector('[data-action="load"]').addEventListener('click', () => {
                    this.loadWorkspaceByName(name);
                    this.closeModal('workspace-manage-modal');
                });
                
                item.querySelector('[data-action="delete"]').addEventListener('click', () => {
                    if (confirm(`Delete workspace "${name}"?`)) {
                        this.deleteWorkspace(name);
                        this.showWorkspaceManageModal(); // Refresh
                    }
                });
                
                listDiv.appendChild(item);
            });
        }
        
        this.showModal('workspace-manage-modal');
    }
    
    loadWorkspaceByName(name) {
        const workspaces = this.getWorkspaces();
        if (!workspaces[name]) return Promise.resolve();
        return this.applyWorkspace(workspaces[name], `Workspace "${name}" loaded`);
    }
    
    /**
     * applyWorkspace restores a saved workspace or an imported file: File →
     * Load workspace…, the Manage workspaces modal and File → Import… all
     * load through it, so a workspace loads the same every way (#574). It
     * sets the template (none empties it), inputs, variables and lookups;
     * the YANG modules (none clears the ones loaded before, and the
     * notification says so); the source-map on/off setting; each theme's
     * custom highlight colours, read at the workspace's optionsVersion; and
     * word wrap. The last output and its Problems are of the old inputs, so
     * they go (clearResults). done is the notification ("Workspace "x"
     * loaded").
     */
    async applyWorkspace(workspace, done) {
        const hadYANG = Object.keys(this.state.yangModules || {}).length > 0;
        const hasYANG = !!(workspace.yangModules && Object.keys(workspace.yangModules).length > 0);
        templateEditor.setValue(workspace.template || '');
        this.setInputs(workspace.inputs, undefined, workspace.inputSamples);
        
        this.state.template = workspace.template || '';
        this.state.variables = workspace.variables || null;
        this.state.lookups = workspace.lookups || {};
        this.state.yangModules = {};
        this.state.compiledTemplate = null;
        
        // Restore YANG modules to the UI (async)
        if (hasYANG) {
            await this.restoreYANGModules(workspace.yangModules);
        } else {
            this.updateYANGModulesList();
        }
        
        // Restore debug settings
        if (workspace.sourceMapsEnabled !== undefined) {
            this.state.sourceMapsEnabled = workspace.sourceMapsEnabled;
            const sourceMapsCheckbox = document.getElementById('source-maps-enabled');
            if (sourceMapsCheckbox) {
                sourceMapsCheckbox.checked = workspace.sourceMapsEnabled;
            }
        }
        
        this.loadCustomColors(workspace, EditorShell.fileOptionsVersion(workspace));
        
        // Restore word wrap settings
        if (workspace.wordWrap) {
            const editors = { input: inputEditor, template: templateEditor, output: outputEditor };
            for (const pane of ['input', 'template', 'output']) {
                const on = workspace.wordWrap[pane];
                if (on === undefined) {
                    continue;
                }
                localStorage.setItem(`wordWrap_${pane}`, on ? 'on' : 'off');
                const box = document.getElementById(`${pane}-word-wrap`);
                if (box) {
                    box.checked = on;
                }
                if (editors[pane]) {
                    editors[pane].updateOptions({ wordWrap: on ? 'on' : 'off' });
                }
            }
        }
        
        this.clearResults();
        this.saveStateToStorage();
        this.refreshContextPanel();
        this.showNotification(hadYANG && !hasYANG ? `${done} (YANG modules cleared)` : done, 'success');
        
        if (this.state.autoProcess) {
            this.process();
        }
    }
    
    deleteWorkspace(name) {
        const workspaces = this.getWorkspaces();
        delete workspaces[name];
        localStorage.setItem('gottp_workspaces', JSON.stringify(workspaces));
        this.showNotification(`Workspace "${name}" deleted`, 'success');
    }
    
    getWorkspaces() {
        const stored = localStorage.getItem('gottp_workspaces');
        return stored ? JSON.parse(stored) : {};
    }
    
    // Storage
    saveStateToStorage() {
        // Also save options state separately
        try {
            localStorage.setItem('gottp-editor-options', JSON.stringify({
                v: EditorShell.OPTIONS_VERSION,
                sourceMapsEnabled: this.state.sourceMapsEnabled,
                theme: this.state.themePreference,
                explainTemplates: this.state.explainTemplates,
                webmcp: this.state.webmcpEnabled,
                sourceMapColorsByTheme: this.state.customColors,
                // The same-command hints dismissed (#567), the latest 200.
                dismissedInputHints: Array.from(this.dismissedInputHints || []).slice(-200)
            }));
        } catch (e) {
            // storage unavailable: the options last for this page only
        }
        // With a library open, the panes hold the library's files: the
        // scratch pad's saved state is left as it was until it comes back.
        if (this.library && this.library.isOpen()) {
            return;
        }
        const state = Object.assign({
            template: this.state.template,
        }, this.savedInputs(), {
            activeInput: this.inputTabs ? this.inputTabs.activeName() : null,
            variables: this.state.variables,
            lookups: this.state.lookups,
            autoProcess: this.state.autoProcess,
            outputFormat: this.state.outputFormat
        });
        // gottp_state first, so the person's edits are saved before the
        // backup takes any room (#585 review round 3, B4); the backup
        // second, under the stamp written with them. A backup that can't be
        // written leaves the earlier stamp in the state (N1): the backup
        // then still describes it, so nothing deleted on purpose since is
        // offered back.
        const backup = this.readSamplesBackup();
        const stamp = this.newSamplesStamp();
        const prevStamp = backup && typeof backup.stamp === 'string' ? backup.stamp : null;
        if (stamp) {
            state.samplesStamp = stamp;
        }
        try {
            localStorage.setItem('gottp_state', JSON.stringify(state));
        } catch (e) {
            // storage unavailable or full: the state lasts for this page only
            return;
        }
        if (stamp && !this.saveSamplesBackup(backup, stamp)) {
            if (prevStamp) {
                state.samplesStamp = prevStamp;
            } else {
                delete state.samplesStamp;
            }
            try {
                localStorage.setItem('gottp_state', JSON.stringify(state));
            } catch (e) {
                // as above
            }
            if (!this.samplesBackupWarned) {
                this.samplesBackupWarned = true;
                this.showNotification('This browser\'s storage is full: the copy of your samples that protects them from older versions of the editor isn\'t being kept. Your work is saved.', 'warning');
            }
        } else if (stamp) {
            this.samplesBackupWarned = false;
        }
    }

    /** newSamplesStamp is a fresh stamp for a save with a samples backup, or null when there is none to keep. */
    newSamplesStamp() {
        if (!this.inputTabs || this.inputTabs.isSampleMode() || typeof EditorSamples === 'undefined') {
            return null;
        }
        return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
    }
    
    /** readSamplesBackup is the backup (#585 review S1), or null when there is none or it can't be read. */
    readSamplesBackup() {
        try {
            const b = JSON.parse(localStorage.getItem(GottpEditor.SAMPLES_BACKUP_KEY) || 'null');
            return b && typeof b === 'object' ? b : null;
        } catch (e) {
            return null;
        }
    }

    /**
     * saveSamplesBackup keeps the inputs' samples, every text, also under
     * a storage key of their own (#585 review S1), which pages from before
     * sample sets never write: when such a page saves the scratch pad,
     * gottp_state loses inputSamples, and offerSampleRestore offers them
     * back. It merges (EditorSamples.nextBackup): an offer not yet answered
     * stays until it is. stamp is also written in gottp_state
     * (samplesStamp), so a load knows whether this page wrote it last
     * (saveStateToStorage writes the state first). It returns whether the
     * backup was written.
     */
    saveSamplesBackup(prev, stamp) {
        try {
            // This page's own unanswered offers stay too, whatever another
            // tab did with the backup meanwhile (#585 review round 5).
            const own = this.sampleRestore ? EditorSamples.pendingOf(this.sampleRestore.offers) : null;
            const next = EditorSamples.nextBackup(prev, this.inputTabs.sampleSets(), stamp, own);
            localStorage.setItem(GottpEditor.SAMPLES_BACKUP_KEY, JSON.stringify(next));
            return true;
        } catch (e) {
            // storage unavailable or full: no backup this time
            return false;
        }
    }

    /**
     * offerSampleRestore, on load (state: the saved gottp_state): the
     * samples the backup has that the state lost, per input
     * (EditorSamples.sampleOffers): an older page saved the scratch pad,
     * keeping only each shown sample, maybe after editing or renaming an
     * input. They are kept as pending in the backup at once, and the hint
     * over the Input pane offers Restore or Discard; nothing is restored
     * unasked, and nothing is dropped unanswered.
     */
    offerSampleRestore(state) {
        if (typeof EditorSamples === 'undefined') {
            return;
        }
        const backup = this.readSamplesBackup();
        const st = Object.assign({}, state || {}, { inputs: EditorInputs.normalizeSavedInputs(state && state.inputs) });
        const offers = EditorSamples.sampleOffers(st, backup);
        this.sampleRestore = offers.length ? { offers } : null;
        if (offers.length) {
            try {
                const b = Object.assign({}, backup, { pending: Object.assign({}, (backup && backup.pending) || {}, EditorSamples.pendingOf(offers)) });
                localStorage.setItem(GottpEditor.SAMPLES_BACKUP_KEY, JSON.stringify(b));
            } catch (e) {
                // storage unavailable: the offer lasts for this page only
            }
        }
        this.updateInputHint();
    }

    /**
     * restoreSamples answers the restore offer. Restore puts the samples
     * back (EditorSamples.applyOffers); Discard forgets them. Either way
     * their pending entries leave the backup.
     */
    restoreSamples(yes) {
        const offer = this.sampleRestore;
        if (!offer) {
            return;
        }
        this.sampleRestore = null;
        const names = offer.offers.map(o => o.from);
        if (yes) {
            const tabs = this.inputTabs;
            this.applySets(EditorSamples.applyOffers(tabs.sampleSets(), offer.offers), tabs.activeName());
            this.showNotification(`Restored the samples of ${EditorInputHints.listNames(names)}`, 'success');
        }
        try {
            // Only the answered offers' texts leave pending: texts another
            // tab merged in since stay (#585 review round 5).
            const b = this.readSamplesBackup();
            if (b && b.pending) {
                b.pending = EditorSamples.answerPending(b.pending, offer.offers);
                localStorage.setItem(GottpEditor.SAMPLES_BACKUP_KEY, JSON.stringify(b));
            }
        } catch (e) {
            // storage unavailable: nothing to forget
        }
        this.saveStateToStorage();
        this.updateInputHint();
    }

    loadWorkspaceFromStorage() {
        // Load options state first. Source maps are on unless a save made
        // after they became the default turned them off.
        let optionsJson = null;
        try {
            optionsJson = localStorage.getItem('gottp-editor-options');
        } catch (e) {
            optionsJson = null;
        }
        const options = EditorShell.readEditorOptions(optionsJson);
        this.state.sourceMapsEnabled = options.sourceMapsEnabled;
        this.state.themePreference = options.theme;
        this.state.explainTemplates = options.explainTemplates;
        this.state.webmcpEnabled = options.webmcp;
        this.dismissedInputHints = new Set(options.dismissedInputHints);
        // Saved before version 4, the colours are the dark theme's.
        const custom = HighlightColors.customColorsFromSaved(options, options.version);
        if (custom) {
            Object.assign(this.state.customColors, custom);
        }
        // The theme and its colours, at once.
        this.applyTheme();
        
        let stored = null;
        try {
            stored = localStorage.getItem('gottp_state');
        } catch (e) {
            stored = null;
        }
        if (!stored) return;
        
        try {
            const state = JSON.parse(stored);
            if (state.template) {
                templateEditor.setValue(state.template);
                this.state.template = state.template;
            }
            if (state.inputs && typeof state.inputs === 'object') {
                this.setInputs(state.inputs, state.activeInput, state.inputSamples);
                this.offerSampleRestore(state);
            }
            if (state.variables) {
                this.state.variables = state.variables;
            }
            if (state.lookups) {
                this.state.lookups = state.lookups;
            }
            if (state.autoProcess !== undefined) {
                this.state.autoProcess = state.autoProcess;
                document.getElementById('auto-process').checked = state.autoProcess;
            }
            if (state.outputFormat) {
                this.state.outputFormat = state.outputFormat;
                document.getElementById('output-format').value = state.outputFormat;
            }
        } catch (error) {
            console.error('Failed to load state from storage:', error);
        }
    }
    
    // Download
    download() {
        if (!this.state.lastResult) {
            this.showNotification('No results to download', 'warning');
            return;
        }
        
        const format = this.state.outputFormat;
        const resultJSON = JSON.stringify(this.state.lastResult);
        
        wasmBridge.formatJSON(resultJSON).then(formatted => {
            let content = '';
            let extension = 'json';
            let mimeType = 'application/json';
            
            switch (format) {
                case 'json':
                    content = formatted;
                    extension = 'json';
                    mimeType = 'application/json';
                    break;
                case 'yaml':
                    wasmBridge.formatYAML(resultJSON).then(yaml => {
                        this.downloadFile(yaml, 'yaml', 'text/yaml');
                    });
                    return;
                case 'csv':
                    wasmBridge.formatCSV(resultJSON).then(csv => {
                        this.downloadFile(csv, 'csv', 'text/csv');
                    });
                    return;
                case 'table':
                    content = formatted;
                    extension = 'json';
                    mimeType = 'application/json';
                    break;
            }
            
            this.downloadFile(content, extension, mimeType);
        });
    }
    
    downloadFile(content, extension, mimeType) {
        const blob = new Blob([content], { type: mimeType });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = `gottp-output.${extension}`;
        a.click();
        URL.revokeObjectURL(url);
    }
    
    // Notifications
    showNotification(message, type = 'info', duration = 3000) {
        const container = document.getElementById('notifications');
        const notification = document.createElement('div');
        notification.className = `notification ${type}`;
        const text = document.createElement('div');
        text.className = 'notification-message';
        text.textContent = message;
        notification.append(text);

        const dismiss = () => {
            notification.style.opacity = '0';
            notification.style.transition = 'opacity 0.3s';
            setTimeout(() => {
                notification.remove();
            }, 300);
        };
        // duration 0 keeps the notification until its close button is
        // clicked: for a long message, read at the reader's pace.
        if (duration === 0) {
            notification.classList.add('persistent');
            const close = document.createElement('button');
            close.type = 'button';
            close.className = 'notification-close';
            close.setAttribute('aria-label', 'Dismiss');
            close.textContent = '\u00d7';
            close.addEventListener('click', dismiss, { once: true });
            notification.prepend(close);
        }

        container.appendChild(notification);

        if (duration !== 0) {
            setTimeout(dismiss, duration);
        }
    }
    
    // YANG Modules
    setupYANGModuleHandlers() {
        // File input - support multiple files
        document.getElementById('yang-file-input').addEventListener('change', async (e) => {
            const files = Array.from(e.target.files);
            if (files.length === 0) {
                return;
            }

            const readErrors = [];
            const pending = [];
            for (const file of files) {
                try {
                    const content = await file.text();
                    pending.push({
                        moduleName: this.extractYANGModuleName(content, file.name.replace(/\.yang$/i, '')),
                        content,
                    });
                } catch (error) {
                    readErrors.push(`${file.name}: failed to read file`);
                }
            }
            // Reset file input so the same files can be selected again if needed
            e.target.value = '';

            const { loaded, failed } = await this.loadYANGModulesInDependencyOrder(pending);
            this.reportYANGLoadResult(loaded, readErrors.concat(failed));
        });
        
        // Load from file button
        document.getElementById('yang-load-file-btn').addEventListener('click', () => {
            document.getElementById('yang-file-input').click();
        });
        
        // Paste button
        document.getElementById('yang-paste-btn').addEventListener('click', () => {
            const container = document.getElementById('yang-paste-container');
            container.style.display = container.style.display === 'none' ? 'block' : 'none';
            document.getElementById('yang-url-input-container').style.display = 'none';
        });
        
        // Load from URL button
        document.getElementById('yang-load-url-btn').addEventListener('click', () => {
            const container = document.getElementById('yang-url-input-container');
            container.style.display = container.style.display === 'none' ? 'block' : 'none';
            document.getElementById('yang-paste-container').style.display = 'none';
        });
        
        // URL load button
        document.getElementById('yang-url-load-btn').addEventListener('click', async () => {
            const url = document.getElementById('yang-url-input').value.trim();
            if (!url) {
                this.showNotification('Please enter a URL', 'warning');
                return;
            }
            try {
                const response = await fetch(url);
                if (!response.ok) {
                    throw new Error(`HTTP ${response.status}`);
                }
                const content = await response.text();
                const moduleName = this.extractYANGModuleName(content, url.split('/').pop().replace('.yang', ''));
                if (await this.loadYANGModuleFromContent(moduleName, content)) {
                    document.getElementById('yang-url-input').value = '';
                    document.getElementById('yang-url-input-container').style.display = 'none';
                }
            } catch (error) {
                this.setYANGLoadStatus(`Failed to load YANG module from URL: ${error.message}`, 'error');
                this.showNotification(`Failed to load YANG module from URL: ${error.message}`, 'error');
            }
        });
        
        // Paste load button
        document.getElementById('yang-paste-load-btn').addEventListener('click', async () => {
            const content = document.getElementById('yang-paste-content').value.trim();
            if (!content) {
                this.showNotification('Please paste YANG module content', 'warning');
                return;
            }
            let moduleName = document.getElementById('yang-module-name').value.trim();
            if (!moduleName) {
                moduleName = this.extractYANGModuleName(content, 'unknown');
            }
            // Keep the pasted text on failure so the user can fix it.
            if (await this.loadYANGModuleFromContent(moduleName, content)) {
                document.getElementById('yang-paste-content').value = '';
                document.getElementById('yang-module-name').value = '';
                document.getElementById('yang-paste-container').style.display = 'none';
            }
        });
    }

    // extractYANGModuleName reads a module's name from its text, ignoring
    // comments; only a YANG identifier is a name (else fallback).
    extractYANGModuleName(content, fallback) {
        return SafeDOM.extractYANGModuleName(content, fallback);
    }

    // Validates a module (syntax, and imports against the modules already
    // loaded) and stores it only if it is valid. Returns true on success.
    async tryLoadYANGModule(moduleName, content) {
        await wasmBridge.loadYANGModule(moduleName, content, this.state.yangModules);
        this.state.yangModules[moduleName] = content;
        this.updateYANGModulesList();
        this.saveStateToStorage();
    }

    async loadYANGModuleFromContent(moduleName, content) {
        try {
            await this.tryLoadYANGModule(moduleName, content);
            this.setYANGLoadStatus(`YANG module '${moduleName}' loaded successfully`, 'success');
            this.showNotification(`YANG module '${moduleName}' loaded successfully`, 'success');
            return true;
        } catch (error) {
            const message = `Failed to load YANG module '${moduleName}': ${this.stripYANGErrorPrefix(error.message)}`;
            this.setYANGLoadStatus(message, 'error');
            this.showNotification(message, 'error');
            return false;
        }
    }

    // Loads several modules, retrying failures while any new module loads, so
    // a set of files whose modules import each other loads in any order.
    async loadYANGModulesInDependencyOrder(modules) {
        const loaded = [];
        let pending = modules.slice();
        let errors = new Map();
        let progress = true;
        while (pending.length > 0 && progress) {
            progress = false;
            const retry = [];
            errors = new Map();
            for (const mod of pending) {
                try {
                    await this.tryLoadYANGModule(mod.moduleName, mod.content);
                    loaded.push(mod.moduleName);
                    progress = true;
                } catch (error) {
                    errors.set(mod.moduleName, this.stripYANGErrorPrefix(error.message));
                    retry.push(mod);
                }
            }
            pending = retry;
        }
        const failed = pending.map(mod => `${mod.moduleName}: ${errors.get(mod.moduleName)}`);
        return { loaded, failed };
    }

    reportYANGLoadResult(loaded, failed) {
        if (failed.length === 0) {
            const message = `Successfully loaded ${loaded.length} YANG module(s): ${loaded.join(', ')}`;
            this.setYANGLoadStatus(message, 'success');
            this.showNotification(message, 'success');
            return;
        }
        const header = loaded.length > 0
            ? `Loaded ${loaded.length} module(s), ${failed.length} failed:`
            : `Failed to load ${failed.length} YANG module(s):`;
        this.setYANGLoadStatus(`${header}\n${failed.join('\n')}`, 'error');
        this.showNotification(`${header} ${failed.join('; ')}`, loaded.length > 0 ? 'warning' : 'error');
    }

    stripYANGErrorPrefix(message) {
        return String(message).replace(/^YANG module loading failed: /, '');
    }

    setYANGLoadStatus(message, type) {
        const status = document.getElementById('yang-load-status');
        if (!status) {
            return;
        }
        if (!message) {
            status.style.display = 'none';
            status.textContent = '';
            return;
        }
        const color = type === 'error' ? 'var(--error-color)' : 'var(--success-color)';
        status.textContent = message;
        status.dataset.status = type;
        status.style.color = color;
        status.style.borderColor = color;
        status.style.display = 'block';
    }
    
    showYANGModulesModal() {
        this.setYANGLoadStatus(null);
        this.shell.openSection('context', 'context-yang');
    }
    
    updateYANGModulesList() {
        const list = document.getElementById('yang-modules-list');
        // Clear all drops yangModules from the state (until Part 4 of #479).
        const modules = Object.keys(this.state.yangModules || {});
        
        // Built with DOM APIs: a module's name can come from a library's
        // schema.yang, so it is only ever text.
        SafeDOM.renderRemovableList(list, modules.map(name => ({
            name,
            detail: `${this.state.yangModules[name].length} bytes`,
        })), name => this.removeYANGModule(name), 'No YANG modules loaded',
        name => this.openYANGViewer(name, this.state.yangModules[name]));
    }

    /**
     * yangViewerModules is every YANG module text the editor holds, for
     * the imports and includes of a module the viewer shows: the library's
     * yang/ folder, a loaded module folder, then the YANG modules list
     * (keyed by module name or file name).
     */
    yangViewerModules() {
        const out = {};
        const dec = b => new TextDecoder().decode(b);
        const files = this.library && this.library.files;
        if (files) {
            for (const [p, b] of files) {
                if (/^yang\/[^/]+\.yang$/.test(p)) {
                    out[p.slice(5)] = dec(b);
                }
            }
        }
        for (const [n, b] of Object.entries(wasmBridge.modules || {})) {
            if (!(n in out)) {
                out[n] = dec(b);
            }
        }
        for (const [n, text] of Object.entries(this.state.yangModules || {})) {
            if (!(n in out)) {
                out[n] = text;
            }
        }
        return out;
    }

    /**
     * openYANGViewer shows a YANG module read-only (#870): its RFC 8340
     * tree (collapsible, each node's details, a search), its highlighted
     * source, and the tree as `gottp yang tree` prints it. A node the
     * open template binds (yang=) links to its group.
     */
    async openYANGViewer(title, content) {
        const body = document.getElementById('yang-viewer-body');
        document.getElementById('yang-viewer-title').textContent = title;
        body.textContent = 'Building the tree…';
        this.showModal('yang-viewer-modal');
        const modules = this.yangViewerModules();
        let r;
        try {
            r = await wasmBridge.yangTree(content, modules);
        } catch (err) {
            body.textContent = `The tree can't be built: ${err.message}`;
            return;
        }
        // The texts the Source tab shows, by module name: the ones the
        // tree was built from (an import's revision, not always the latest).
        const sources = Object.assign({}, r.sources || {});
        sources[r.tree.module] = content;
        const template = templateEditor ? templateEditor.getValue() : '';
        const links = YANGViewer.templateLinks(template);
        YANGViewer.render(body, {
            tree: r.tree,
            text: r.text,
            sources,
            links,
            bindings: await this.yangViewerBindings([...links.keys()]),
            onLink: (l) => {
                this.closeModal('yang-viewer-modal');
                if (templateEditor) {
                    templateEditor.revealLineInCenter(l.line);
                    templateEditor.setPosition({ lineNumber: l.line, column: 1 });
                    templateEditor.focus();
                }
            },
        });
    }
    
    /**
     * yangViewerBindings asks the engine what each of the open template's
     * yang= paths binds, over the modules the template's check uses (#883):
     * a library parser's gate 2 modules, else the YANG modules list. The
     * viewer links only these; on an error, nothing is linked.
     */
    async yangViewerBindings(paths) {
        if (!paths.length) {
            return null;
        }
        try {
            if (this.library && this.library.isOpen()) {
                const entry = this.library.current;
                if (!entry) {
                    return null;
                }
                const res = await wasmBridge.engineYANGBindings(this.library.parserFiles(entry), entry.parser.path, paths);
                return res.error ? null : res.result.bindings;
            }
            return (await wasmBridge.yangBindings(paths, this.state.yangModules)).bindings;
        } catch (err) {
            console.warn('YANG viewer: the template\'s bindings can\'t be resolved:', err);
            return null;
        }
    }

    removeYANGModule(moduleName) {
        delete this.state.yangModules[moduleName];
        this.updateYANGModulesList();
        this.saveStateToStorage();
        this.showNotification(`YANG module '${moduleName}' removed`, 'info');
    }
    
    async restoreYANGModules(yangModules) {
        if (!yangModules || Object.keys(yangModules).length === 0) {
            return;
        }
        
        // Clear existing modules first
        this.state.yangModules = {};
        
        // Restore each YANG module
        for (const [moduleName, content] of Object.entries(yangModules)) {
            // Always restore to state (even if validation fails)
            this.state.yangModules[moduleName] = content;
            
            // Try to validate, but don't fail if validation errors
            try {
                await wasmBridge.loadYANGModule(moduleName, content);
            } catch (error) {
                // Validation failed, but we still restore the module
                // This allows restoring modules that were previously loaded
                // The module will still be available for use during parsing
            }
        }
        
        // Update the UI
        this.updateYANGModulesList();
        this.saveStateToStorage();
    }
    
    displayValidationErrors(validationResults) {
        if (!validationResults || Object.keys(validationResults).length === 0) {
            // Clear any existing validation markers
            if (templateEditor) {
                const model = templateEditor.getModel();
                monaco.editor.setModelMarkers(model, 'yang-validation', []);
            }
            return;
        }
        
        // Set markers in editor (the template's group lines). The Problems
        // badge and the status bar count them; there is no toast.
        if (typeof setYANGValidationErrors === 'function') {
            setYANGValidationErrors(validationResults);
        }
    }
    
    /**
     * Set Monaco editor markers for macro compilation warnings
     * @param {Array<string>} warnings - Array of warning messages
     */
    setMacroWarnings(warnings) {
        if (!templateEditor || !warnings || warnings.length === 0) {
            return [];
        }
        
        const model = templateEditor.getModel();
        const templateText = model.getValue();
        const markers = [];
        
        // Find all <macro> tags in the template
        const macroRegex = /<macro[^>]*>([\s\S]*?)<\/macro>/gi;
        let macroMatch;
        let macroIndex = 0;
        
        while ((macroMatch = macroRegex.exec(templateText)) !== null) {
            const macroContent = macroMatch[1];
            const macroStartIndex = macroMatch.index;
            const macroTagStart = macroMatch[0].indexOf('>') + 1;
            const macroContentStart = macroStartIndex + macroTagStart;
            
            // Find line number for the start of this macro
            const beforeMacro = templateText.substring(0, macroContentStart);
            const macroStartLine = (beforeMacro.match(/\n/g) || []).length + 1;
            
            // Check each warning to see if it's for this macro
            for (const warning of warnings) {
                // Extract line number from warning if present (format: "on line X")
                const lineMatch = warning.match(/on line (\d+)/i);
                let warningLine = null;
                if (lineMatch) {
                    warningLine = parseInt(lineMatch[1], 10);
                }
                
                // If warning mentions a line number, use it relative to macro start
                // Otherwise, mark the first line of the macro content
                let actualLine = macroStartLine;
                if (warningLine && warningLine > 0) {
                    // Count lines in macro content
                    const macroLines = macroContent.split('\n');
                    if (warningLine <= macroLines.length) {
                        actualLine = macroStartLine + warningLine - 1;
                    } else {
                        actualLine = macroStartLine + macroLines.length - 1;
                    }
                } else {
                    // No line number, mark the first line of macro content (after the <macro> tag)
                    actualLine = macroStartLine + 1;
                }
                
                const cleanMessage = warning.replace(/^macro \(language=[^)]+\): /, ''); // Remove language prefix
                
                markers.push({
                    severity: monaco.MarkerSeverity.Warning,
                    startLineNumber: actualLine,
                    startColumn: 1,
                    endLineNumber: actualLine,
                    endColumn: 999,
                    message: cleanMessage
                });
            }
            
            macroIndex++;
        }
        
        // If we couldn't find macro tags but have warnings, mark the first line
        if (markers.length === 0 && warnings.length > 0) {
            markers.push({
                severity: monaco.MarkerSeverity.Warning,
                startLineNumber: 1,
                startColumn: 1,
                endLineNumber: 1,
                endColumn: 999,
                message: warnings[0].replace(/^macro \(language=[^)]+\): /, '')
            });
        }
        
        monaco.editor.setModelMarkers(model, 'macro-warnings', markers);
        return markers;
    }
    
    /**
     * Clear macro warning markers
     */
    clearMacroWarnings() {
        if (!templateEditor) return;
        
        const model = templateEditor.getModel();
        monaco.editor.setModelMarkers(model, 'macro-warnings', []);
    }
    
    /**
     * Toggle word wrap for an editor
     * @param {string} editorName - Name of the editor ('input', 'template', 'output')
     * @param {boolean} enabled - Whether word wrap should be enabled
     */
    toggleWordWrap(editorName, enabled) {
        let editor = null;
        switch (editorName) {
            case 'input':
                editor = inputEditor;
                break;
            case 'template':
                editor = templateEditor;
                break;
            case 'output':
                editor = outputEditor;
                break;
        }
        
        if (editor) {
            editor.updateOptions({
                wordWrap: enabled ? 'on' : 'off'
            });
            
            // Save to localStorage
            localStorage.setItem(`wordWrap_${editorName}`, enabled ? 'on' : 'off');
        }
    }
    
    setupOptionsHandlers() {
        // Source maps toggle
        const sourceMapsCheckbox = document.getElementById('source-maps-enabled');
        if (sourceMapsCheckbox) {
            sourceMapsCheckbox.checked = this.state.sourceMapsEnabled;
            sourceMapsCheckbox.addEventListener('change', (e) => {
                this.state.sourceMapsEnabled = e.target.checked;
                for (const id of ['problems-hint', 'notes-hint']) {
                    const hint = document.getElementById(id);
                    if (hint) {
                        hint.hidden = e.target.checked;
                    }
                }
                const colorControls = document.getElementById('source-map-color-controls');
                if (colorControls) {
                    colorControls.style.display = e.target.checked ? 'block' : 'none';
                }
                this.saveStateToStorage();
                
                // If disabled, clear existing decorations and navigation data
                if (!e.target.checked) {
                    this.clearInputDecorations();
                    this.inputTabs.setCounts({});
                    // Clear output decorations
                    if (this.state.outputSourceMapDecorations && this.state.outputSourceMapDecorations.length > 0) {
                        const outputEditor = getOutputEditor();
                        if (outputEditor) {
                            outputEditor.deltaDecorations(this.state.outputSourceMapDecorations, []);
                        }
                        this.state.outputSourceMapDecorations = [];
                    }
                    // Clear navigation click/hover decorations
                    const inputEditor = getInputEditor();
                    if (inputEditor && typeof window !== 'undefined') {
                        // Access the global variables from monaco-config.js
                        if (window.currentInputClickDecorations && window.currentInputClickDecorations.length > 0) {
                            inputEditor.deltaDecorations(window.currentInputClickDecorations, []);
                            window.currentInputClickDecorations.length = 0; // Clear array
                        }
                        if (window.currentInputHoverDecorations && window.currentInputHoverDecorations.length > 0) {
                            inputEditor.deltaDecorations(window.currentInputHoverDecorations, []);
                            window.currentInputHoverDecorations.length = 0; // Clear array
                        }
                    }
                    const outputEditor = getOutputEditor();
                    if (outputEditor && typeof window !== 'undefined') {
                        if (window.currentOutputHoverDecorations && window.currentOutputHoverDecorations.length > 0) {
                            outputEditor.deltaDecorations(window.currentOutputHoverDecorations, []);
                            window.currentOutputHoverDecorations.length = 0; // Clear array
                        }
                    }
                    // Clear navigation data to disable click handlers
                    if (typeof buildSourceMapNavigationData === 'function') {
                        buildSourceMapNavigationData(null, this.inputTabs.activeKey());
                    }
                } else if (e.target.checked && this.state.lastSourceMap) {
                    // If enabled and we have a source map, visualize it
                    this.visualizeSourceMap(this.state.lastSourceMap);
                }
            });
        }
        
        // Color/opacity controls: each writes its own key of
        // sourceMapColors, and updateSourceMapColors redraws its CSS and
        // swatch.
        this.colorControls().forEach(control => {
            const colorInput = document.getElementById(`${control.id}-color`);
            const opacityInput = document.getElementById(`${control.id}-opacity`);
            const opacityValue = document.getElementById(`${control.id}-opacity-value`);
            if (!colorInput || !opacityInput || !opacityValue) {
                return;
            }
            // A change is the current theme's custom colour (#573).
            const updateColor = () => {
                const color = colorInput.value;
                const opacity = parseInt(opacityInput.value, 10);
                this.state.customColors[this.state.theme][control.key] = { color, opacity };
                this.state.sourceMapColors = HighlightColors.effectiveColors(this.state.customColors, this.state.theme);
                this.updateSourceMapColors();
                this.saveStateToStorage();
            };
            colorInput.addEventListener('input', updateColor);
            opacityInput.addEventListener('input', updateColor);
        });
        this.syncColorControls();

        // Reset: the current theme's palette, its custom colours dropped.
        const resetColors = document.getElementById('reset-highlight-colors');
        if (resetColors) {
            resetColors.addEventListener('click', () => {
                this.state.customColors[this.state.theme] = {};
                this.state.sourceMapColors = HighlightColors.effectiveColors(this.state.customColors, this.state.theme);
                this.updateSourceMapColors();
                this.saveStateToStorage();
            });
        }

        // Generate → Explain generated templates (#562).
        const explainCheckbox = document.getElementById('explain-templates');
        if (explainCheckbox) {
            explainCheckbox.checked = this.state.explainTemplates !== false;
            explainCheckbox.addEventListener('change', (e) => {
                this.state.explainTemplates = e.target.checked;
                this.saveStateToStorage();
            });
        }

        // Browser agents → Offer the editor's tools (#609).
        const webmcpCheckbox = document.getElementById('webmcp-enabled');
        if (webmcpCheckbox) {
            webmcpCheckbox.checked = this.state.webmcpEnabled === true;
            webmcpCheckbox.addEventListener('change', (e) => {
                this.state.webmcpEnabled = e.target.checked;
                this.saveStateToStorage();
                this.applyWebMCP();
            });
        }

        // Appearance → Theme (#573). System follows the browser live.
        const themeSelect = document.getElementById('theme-select');
        if (themeSelect) {
            themeSelect.value = this.state.themePreference;
            themeSelect.addEventListener('change', () => this.setThemePreference(themeSelect.value));
        }
        if (!this.stopWatchingSystemTheme) {
            this.stopWatchingSystemTheme = EditorTheme.watchSystemTheme(window, () => {
                if (this.state.themePreference === 'system') {
                    this.applyTheme();
                }
            });
        }
        
        // Initialize color controls visibility
        const colorControlsDiv = document.getElementById('source-map-color-controls');
        if (colorControlsDiv) {
            colorControlsDiv.style.display = this.state.sourceMapsEnabled ? 'block' : 'none';
        }
    }
    
    /** The Settings panel's colour controls: element id prefix and sourceMapColors key. */
    colorControls() {
        return [
            // Input
            { id: 'matched-gutter', key: 'matchedGutter' },
            { id: 'unmatched-gutter', key: 'unmatchedGutter' },
            { id: 'group-highlight', key: 'groupHighlight' },
            { id: 'match-highlight', key: 'matchHighlight' },
            { id: 'variable-highlight', key: 'variableHighlight' },
            { id: 'hover-highlight', key: 'hoverHighlight' },
            // Output
            { id: 'output-group-highlight', key: 'outputGroupHighlight' }
        ];
    }
    
    /**
     * setThemePreference saves the Theme setting ("system", "light" or
     * "dark") and draws its theme.
     */
    setThemePreference(pref) {
        this.state.themePreference = EditorTheme.normalizePreference(pref);
        this.applyTheme();
        this.saveStateToStorage();
    }

    /**
     * applyTheme draws the theme the preference resolves to (System: the
     * browser's): the page's colours (data-theme), the Monaco theme, and
     * the theme's highlight colours, swatches included.
     */
    applyTheme() {
        const theme = EditorTheme.resolveTheme(this.state.themePreference, EditorTheme.prefersLight(window));
        this.state.theme = EditorTheme.applyDocumentTheme(document, theme);
        if (typeof monaco !== 'undefined' && monaco.editor) {
            monaco.editor.setTheme(EditorTheme.monacoThemeName(this.state.theme));
        }
        this.state.sourceMapColors = HighlightColors.effectiveColors(this.state.customColors, this.state.theme);
        this.updateSourceMapColors();
        const themeSelect = document.getElementById('theme-select');
        if (themeSelect && themeSelect.value !== this.state.themePreference) {
            themeSelect.value = this.state.themePreference;
        }
    }

    /**
     * loadCustomColors takes a config or workspace file's highlight colours
     * (written at options version version): they replace the custom colours
     * of each theme the file carries (a file before v4 carries the dark
     * theme's only), and the current theme's are drawn.
     */
    loadCustomColors(file, version) {
        const custom = HighlightColors.customColorsFromSaved(file, version);
        if (!custom) {
            return;
        }
        Object.assign(this.state.customColors, custom);
        this.state.sourceMapColors = HighlightColors.effectiveColors(this.state.customColors, this.state.theme);
        this.updateSourceMapColors();
    }

    /**
     * syncColorControls shows sourceMapColors in the Settings panel: each
     * control's colour, opacity and swatch (the colour at its opacity over
     * the current theme's editor background, with its sample text).
     */
    syncColorControls() {
        if (typeof document === 'undefined' || !document.getElementById) {
            return;
        }
        for (const control of this.colorControls()) {
            const entry = this.state.sourceMapColors[control.key];
            if (!entry) {
                continue;
            }
            const colorInput = document.getElementById(`${control.id}-color`);
            const opacityInput = document.getElementById(`${control.id}-opacity`);
            const opacityValue = document.getElementById(`${control.id}-opacity-value`);
            const swatch = document.getElementById(`${control.id}-swatch`);
            if (colorInput && colorInput.value !== entry.color) {
                colorInput.value = entry.color;
            }
            if (opacityInput && String(opacityInput.value) !== String(entry.opacity)) {
                opacityInput.value = entry.opacity;
            }
            if (opacityValue) {
                opacityValue.textContent = `${entry.opacity}%`;
            }
            if (swatch) {
                const t = HighlightColors.THEMES[this.state.theme] || HighlightColors.THEMES.dark;
                const s = HighlightColors.swatchStyle(entry, t.background, control.key, t.foreground);
                swatch.style.backgroundColor = s.background;
                swatch.style.color = s.foreground;
                const overlay = swatch.firstElementChild;
                if (overlay) {
                    // Line markers are a bar in the gutter; the rest fill
                    // the text's background.
                    overlay.style.backgroundColor = s.kind === 'gutter' ? 'transparent' : s.overlay;
                    overlay.style.boxShadow = s.kind === 'gutter' ? `inset 6px 0 0 ${s.overlay}` : '';
                    overlay.style.paddingLeft = s.kind === 'gutter' ? '14px' : '';
                }
                const label = document.getElementById(`${control.id}-label`);
                const description = HighlightColors.swatchDescription(label ? label.textContent.trim() : control.key, entry, t.background);
                swatch.setAttribute('aria-label', description);
                swatch.title = description;
            }
        }
    }
    
    /**
     * updateSourceMapColors writes each control's CSS (each in a style
     * element of its own, for the classes it alone owns) and its swatch.
     */
    updateSourceMapColors() {
        HighlightColors.applySourceMapColorRules(document, this.state.sourceMapColors);
        this.syncColorControls();
    }
    
    // Options: the Settings panel (onPanelOpen syncs its controls).
    showOptionsModal() {
        this.shell.openPanel('settings');
    }
    
    /**
     * visualizeSourceMap decorates every input's model with what matched,
     * builds the navigation data for the shown input, and puts each tab's
     * count of unmatched lines on it.
     */
    visualizeSourceMap(sourceMap) {
        this.clearInputDecorations();
        if (sourceMap && sourceMap.Inputs && typeof applySourceMapDecorations === 'function') {
            for (const name of Object.keys(sourceMap.Inputs)) {
                const model = this.inputTabs.modelOf(name);
                if (model) {
                    this.state.sourceMapDecorations[name] = { model, ids: applySourceMapDecorations(sourceMap, name, model) };
                }
            }
        }
        this.buildInputNavigation();
        const counts = {};
        // Each tab's count: a scratch input's, or a capture's of the open set.
        const sampleCounts = {};
        // How many of each count Problems lists, as gate 1 failures (#906).
        const inProblems = {};
        if (!this.inputTabs.isSampleMode() || this.inputTabs.isCaptureMode()) {
            const split = EditorProblems.unmatchedSplit(Object.assign({}, this.problemSources, { sourceMap }));
            for (const [name, c] of Object.entries(split)) {
                counts[name] = c.lines;
                inProblems[name] = c.inProblems;
            }
            // Each sample's own count on the sample strip (#585), the
            // shown one's from this parse.
            for (const [input, sample] of Object.entries(this.problemSources.shownSamples || {})) {
                sampleCounts[input] = { [sample]: counts[input] || 0 };
            }
            for (const r of this.problemSources.sampleRuns || []) {
                const own = EditorProblems.unmatchedLines(r.sourceMap, { [r.input]: r.inputs[r.input] })[r.input] || [];
                sampleCounts[r.input] = sampleCounts[r.input] || {};
                sampleCounts[r.input][r.sample] = own.length;
            }
        }
        this.inputTabs.setCounts(counts, sampleCounts, inProblems);
    }
    
    // ---- Problems ------------------------------------------------------

    /**
     * problemInputLabels names the parsed inputs as the Input pane does,
     * for the Problems and Notes rows (#905): a single-command library
     * parser's one input (the editor's Default_Input) is its shown sample,
     * the name the library's rows give it. Elsewhere an input's tab is its
     * name: null.
     */
    problemInputLabels(inputs) {
        const tabs = this.inputTabs;
        const names = Object.keys(inputs || {});
        if (!tabs || !tabs.isSampleMode() || tabs.isCaptureMode() || names.length !== 1) {
            return null;
        }
        const sample = tabs.activeName();
        return sample ? { [names[0]]: sample } : null;
    }

    /**
     * renderProblems lists every problem (EditorProblems.collectProblems)
     * in the Problems tab or the Notes tab (EditorProblems.blocks, #867),
     * each with its badge (Problems: red with any error, else amber;
     * Notes: neutral), and updates the status bar and the Output markers,
     * which go on every row, whichever tab lists it.
     */
    renderProblems() {
        const P = EditorProblems;
        this.problems = P.collectProblems(this.problemSources);
        const tabs = P.splitProblems(this.problems);
        const counts = P.problemCounts(tabs.problems);
        const $ = id => document.getElementById(id);
        const badge = $('problems-badge');
        if (badge) {
            const n = tabs.problems.length;
            badge.hidden = n === 0;
            badge.textContent = String(n);
            badge.classList.toggle('badge-error', counts.errors > 0);
        }
        const notesBadge = $('notes-badge');
        if (notesBadge) {
            notesBadge.hidden = tabs.notes.length === 0;
            notesBadge.textContent = String(tabs.notes.length);
        }
        // Source maps off: neither tab's rows have input locations.
        for (const id of ['problems-hint', 'notes-hint']) {
            const hint = $(id);
            if (hint) {
                hint.hidden = !!this.state.sourceMapsEnabled;
            }
        }
        const note = $('problems-note');
        if (note) {
            note.hidden = !this.problemSources.compareNote;
            note.textContent = this.problemSources.compareNote || '';
        }
        // Notes' unmatched lines; those gate 1 fails are Problems' rows
        // (#886), which the footer counts too (#906), as an input tab's
        // count does.
        const unmatched = this.problems.filter(p => p.kind === 'unmatched').length;
        const failed = Object.values(P.unmatchedSplit(this.problemSources)).reduce((n, c) => n + c.inProblems, 0);
        const um = $('problems-unmatched');
        if (um) {
            um.hidden = unmatched === 0;
            um.textContent = `${unmatched} unmatched line${unmatched === 1 ? '' : 's'}`
                + (failed > 0 ? ` (${failed} more in Problems: gate 1 fails ${failed === 1 ? 'it' : 'them'})` : '');
        }
        for (const [tab, rows] of [['problems', tabs.problems], ['notes', tabs.notes]]) {
            const empty = $(`${tab}-empty`);
            if (empty) {
                empty.hidden = rows.length > 0;
            }
        }
        // With 2+ inputs, each row names its input (#566), and with an
        // input of several samples, its sample (#585).
        const hc = this.inputHintContext();
        this.problemChipNames = hc.names;
        this.problemChipSamples = hc.sampleCounts;
        for (const [tab, rows] of [['problems', tabs.problems], ['notes', tabs.notes]]) {
            const list = $(`${tab}-list`);
            if (list) {
                list.replaceChildren(...rows.map(p => this.problemRow(p)));
            }
        }
        if (typeof this.updateStatusBar === 'function') {
            this.updateStatusBar();
        }
        this.renderOutputMarkers();
    }

    /** problemRow is one row of the Problems or Notes tab: text only, never HTML. */
    problemRow(p) {
        const li = document.createElement('li');
        li.className = 'problem-item';
        const row = document.createElement('button');
        row.className = 'problem-row';
        row.dataset.severity = p.severity;
        row.title = 'Go to it';
        const icon = document.createElement('span');
        icon.className = 'problem-icon';
        icon.setAttribute('aria-label', p.severity);
        icon.textContent = '●';
        const msg = document.createElement('span');
        msg.className = 'problem-message';
        msg.textContent = (p.kind === 'yang' && p.field ? `${p.field} — ` : '') + p.message;
        const loc = document.createElement('span');
        loc.className = 'problem-location';
        loc.textContent = EditorProblems.problemLocation(p);
        row.append(icon, msg, loc);
        row.addEventListener('click', () => this.jumpToProblem(p));
        const chip = typeof EditorInputHints === 'undefined' ? null : EditorInputHints.problemChip(p, this.problemChipNames, this.problemChipSamples);
        if (chip) {
            const c = document.createElement('button');
            c.type = 'button';
            c.className = 'problem-chip';
            c.dataset.kind = chip.kind;
            c.textContent = chip.text;
            c.title = chip.title;
            c.addEventListener('click', () => this.jumpToChip(p, chip));
            li.append(c);
        }
        li.append(row);
        if (Array.isArray(p.actions) && p.actions.length && this.library) {
            const actions = document.createElement('span');
            actions.className = 'problem-actions';
            for (const a of p.actions) {
                const b = document.createElement('button');
                b.className = 'button-secondary';
                b.textContent = a === 'accept' ? 'Accept…' : 'Anonymize…';
                b.title = a === 'accept'
                    ? 'Accept this value as safe to publish (recorded in guard.yaml)'
                    : 'Anonymize this sample in place, with this value preset';
                b.addEventListener('click', () => this.library.guardAction(a, p.finding));
                actions.append(b);
            }
            li.append(actions);
        }
        return li;
    }

    /** The formatted output's text, or null when Output doesn't show it in Monaco. */
    outputText() {
        const ed = typeof getOutputEditor === 'function' ? getOutputEditor() : null;
        if (!ed || this.problemSources.compileError || this.state.lastResult === null || this.state.lastResult === undefined) {
            return null;
        }
        const model = ed.getModel();
        return model ? model.getValue() : null;
    }

    /**
     * jumpToChip follows a Problems row's input chip (#566): an input chip
     * opens that input's tab at the problem's line (or says the input is
     * gone, renamed or removed since the parse); a template chip goes to
     * the problem's template line (or its group's); otherwise where the row
     * itself goes.
     */
    jumpToChip(p, chip) {
        if (chip.kind === 'input') {
            if (!this.inputTabs || !this.inputTabs.hasTab(chip.input)) {
                this.showNotification(`Input "${chip.input}" no longer exists; process again to update Problems`, 'warning');
                return;
            }
            if (chip.sample && typeof this.inputTabs.hasSample === 'function' && !this.inputTabs.hasSample(chip.input, chip.sample)) {
                this.showNotification(`Sample "${chip.input}/${chip.sample}" no longer exists; process again to update Problems`, 'warning');
                return;
            }
            this.revealInput(chip.input, p.line || 1, p.line ? p.column || 1 : 1, chip.sample);
            return;
        }
        if (chip.kind === 'template') {
            const line = p.templateLine || (p.group ? EditorProblems.templateGroupLine(this.state.template, p.group) : null);
            if (line) {
                this.revealTemplateLine(line);
                return;
            }
        }
        this.jumpToProblem(p);
    }

    /** jumpToProblem goes to a problem's first available place. */
    jumpToProblem(p) {
        const P = EditorProblems;
        const format = this.state.outputFormat;
        const text = this.outputText();
        if (p.kind === 'yang' || p.kind === 'diff') {
            const ctx = { sourceMap: this.problemSources.sourceMap, inputNames: Object.keys(this.problemSources.inputs || {}), inputOrder: this.problemSources.inputOrder };
            const range = text === null ? null : (p.kind === 'diff' ? P.diffRange(p, text, format) : P.outputRange(p, text, format, ctx));
            if (range) {
                this.revealOutput(range);
                return;
            }
            if (p.kind === 'diff') {
                this.showNotification('The output has no value at that place in this format: try JSON or YAML.', 'info');
                return;
            }
            if (p.input && p.line) {
                this.revealInput(p.input, p.line, p.column || 1, p.sample);
                return;
            }
            const line = P.templateGroupLine(this.state.template, p.group);
            this.revealTemplateLine(line || 1);
            return;
        }
        if (p.kind === 'library-note' && this.shell && typeof this.shell.openPanel === 'function') {
            this.shell.openPanel('generate');
            return;
        }
        if (p.kind === 'generate' && p.row && this.generate) {
            this.generate.goTo(p.row);
            return;
        }
        if ((p.kind === 'unmatched' || p.kind === 'guard' || p.kind === 'library' || p.kind === 'sample') && p.input && (p.line || p.sample)) {
            this.revealInput(p.input, p.line || 1, p.column || 1, p.sample);
            return;
        }
        this.revealTemplateLine(p.templateLine || 1);
    }

    /**
     * clearParseProblems drops the last parse's problems (when the panes
     * change under it: Clear all, a library closing); the next Process
     * brings them back.
     */
    clearParseProblems() {
        Object.assign(this.problemSources, { validationResults: null, sourceMap: null, inputs: null, inputOrder: null, sampleRuns: null, shownSamples: null, inputLabels: null, compileError: null, macroMarkers: [] });
        this.renderProblems();
    }

    /**
     * clearResults drops the last parse's output and what came of it (its
     * Problems rows and chips, the source-map decorations and navigation,
     * the Output label's item number) when they are of inputs that are
     * gone: a workspace loaded or imported, an input renamed or removed
     * (#566 review). The next parse makes them again.
     */
    clearResults() {
        this.state.lastResult = null;
        this.state.lastSourceMap = null;
        const out = typeof getOutputEditor === 'function' ? getOutputEditor() : null;
        const model = out && out.getModel();
        if (model) {
            if (this.state.outputSourceMapDecorations && this.state.outputSourceMapDecorations.length) {
                this.state.outputSourceMapDecorations = out.deltaDecorations(this.state.outputSourceMapDecorations, []);
            }
            model.setValue('');
        }
        this.clearInputDecorations();
        if (typeof buildSourceMapNavigationData === 'function') {
            buildSourceMapNavigationData(null);
        }
        this.clearParseProblems();
        this.updateInputViews();
    }

    /** Library mode's failures and warnings for the open parser (or none). */
    setLibraryProblems(failures, warnings, input) {
        const none = (!failures || failures.length === 0) && (!warnings || warnings.length === 0);
        this.problemSources.library = none ? null : { failures: failures || [], warnings: warnings || [], input: input || null };
        this.renderProblems();
        // The tab counts' tooltips say which lines gate 1 fails (#906):
        // the verdict may come after the parse that counted them.
        const tabs = this.inputTabs;
        if (tabs && typeof tabs.setCountsInProblems === 'function' && (!tabs.isSampleMode() || tabs.isCaptureMode())) {
            const inProblems = {};
            for (const [name, c] of Object.entries(EditorProblems.unmatchedSplit(this.problemSources))) {
                inProblems[name] = c.inProblems;
            }
            tabs.setCountsInProblems(inProblems);
        }
    }

    /**
     * Library mode's compare with the approved output, while it is current
     * (null otherwise), and the note Problems shows instead (for example
     * "the compare runs on Save").
     */
    setLibraryCompare(compare, note) {
        this.problemSources.compare = compare || null;
        this.problemSources.compareNote = note || null;
        this.renderProblems();
    }

    /** The Generate panel's failures for the template it loaded (rows of EditorGenerate.failureRows), or null. */
    setGenerateProblems(rows) {
        this.problemSources.generate = rows && rows.length ? rows : null;
        this.renderProblems();
    }

    /** The sample guard's findings in the open sample. */
    setGuardProblems(findings, input) {
        this.problemSources.guard = findings && findings.length ? { findings, input: input || null } : null;
        this.renderProblems();
    }

    /**
     * The open parser's verdict for the status bar: {kind, text, note}, or
     * null. note ({short, text}, or null) is the verdict's schema note
     * (#494): the template binds yang= paths with no schema, saved or
     * bound. A mark and a tooltip on the status bar, and an info row in
     * Notes.
     */
    setLibraryVerdict(v) {
        this.libraryVerdict = v || null;
        const note = v && v.note ? v.note.text : null;
        if (note !== (this.problemSources.libraryNote || null)) {
            this.problemSources.libraryNote = note;
            this.renderProblems();
        }
        if (typeof this.updateStatusBar === 'function') {
            this.updateStatusBar();
        }
    }

    /**
     * updateStatusBar shows the library verdict, the problem count (the
     * Problems tab's rows: red with an error, amber with warnings only),
     * the Notes tab's count, never coloured, and the number of inputs. Timing is updateOutputStats'.
     */
    updateStatusBar() {
        const $ = id => document.getElementById(id);
        const tabs = EditorProblems.splitProblems(this.problems);
        // Both buttons open showProblems' tab, and their titles say which.
        const shows = this.statusBarTab() === 'notes' ? 'the notes' : 'the problems';
        const verdict = $('status-verdict');
        if (verdict) {
            const v = this.libraryVerdict;
            verdict.hidden = !v;
            verdict.className = 'status-item status-button' + (v ? ` status-${v.kind}` : '');
            verdict.textContent = v ? `● ${v.text}${v.note ? ` (${v.note.short})` : ''}` : '';
            verdict.title = v ? `${v.text}: show ${shows}${v.note ? `\n${v.note.text}` : ''}` : '';
        }
        const counts = EditorProblems.problemCounts(tabs.problems);
        const n = tabs.problems.length;
        const k = tabs.notes.length;
        const problems = $('status-problems');
        if (problems) {
            // The notes passed: they never colour it.
            problems.className = 'status-item status-button' + (counts.errors ? ' status-error' : n ? ' status-warning' : '');
            problems.title = `Show ${shows}`;
            problems.textContent = (n === 0 ? 'No problems' : `● ${n} problem${n === 1 ? '' : 's'}`) + (k ? `, ${k} note${k === 1 ? '' : 's'}` : '');
        }
        const inputs = $('status-inputs');
        if (inputs) {
            const k = Object.keys(this.state.inputs || {}).length;
            const tabs = this.inputTabs;
            const n = tabs && !tabs.isSampleMode() && typeof tabs.sampleCount === 'function'
                ? tabs.names().reduce((a, name) => a + tabs.sampleCount(name), 0) : k;
            inputs.textContent = `${k} input${k === 1 ? '' : 's'}${n > k ? `, ${n} samples` : ''}`;
        }
        this.updateInputViews();
    }

    // ---- Browser agents (WebMCP, #609) -----------------------------------

    /** setupWebMCP makes the WebMCP controller over this page; on only when the setting is. */
    setupWebMCP() {
        this.webmcp = new EditorWebMCP.Controller(window, this.webmcpPage(), { onChange: () => this.renderWebMCP() });
        const status = document.getElementById('status-webmcp');
        if (status) {
            status.addEventListener('click', () => this.shell.openPanel('settings'));
        }
        this.applyWebMCP();
    }

    applyWebMCP() {
        if (!this.webmcp) return;
        if (this.state.webmcpEnabled) {
            this.webmcp.enable().catch(err => this.showNotification(`Browser agents: ${err.message}`, 'error'));
        } else {
            this.webmcp.disable();
        }
        this.renderWebMCP();
    }

    /**
     * webmcpPage is the page state the WebMCP tools work on (js/webmcp.js
     * documents it): the scratch pad's inputs or the open parser's
     * samples, Template, Generate's check source and reference doc.
     */
    webmcpPage() {
        const app = this;
        const lib = () => (app.library && app.library.isOpen() ? app.library : null);
        return {
            engine: wasmBridge,
            context() {
                const l = lib();
                if (!l) return { mode: 'scratch' };
                const e = l.current;
                if (!e) return { mode: 'library', parser: null };
                // The template and revision by their addresses (ADR 0005),
                // as the Library panel's tree reads them from the engine.
                const info = l.tree && window.LibraryTree ? window.LibraryTree.parserInfo(l.tree, e.parser.path) : null;
                return window.EditorWebMCP.libraryContext(e, info);
            },
            inputs() {
                const l = lib();
                if (!l) {
                    // Each sample of an input with several is its own
                    // input to the tools, named input/sample (#585).
                    const out = [];
                    for (const [name, set] of Object.entries(app.inputTabs.sampleSets())) {
                        if (set.samples.length === 1) {
                            out.push({ name, text: set.samples[0].text });
                            continue;
                        }
                        for (const smp of set.samples) {
                            out.push({ name: `${name}/${smp.name}`, text: smp.text, input: name, sample: smp.name });
                        }
                    }
                    return out;
                }
                const e = l.current;
                if (!e) return [];
                if (!e.multi_input) {
                    return e.samples.map(s => ({ name: s.name, text: l.sampleText(e, s.name), path: s.path }));
                }
                // A multi-input parser: each set's captures, named set/input.
                const out = [];
                for (const s of e.samples) {
                    for (const input of Object.keys(e.inputs || {}).sort()) {
                        out.push({ name: `${s.name}/${input}`, text: l.captureText(e, s.name, input), path: l.capturePath(e, s.name, input) || undefined, command: e.inputs[input] });
                    }
                }
                return out;
            },
            // The library as saved, and with the open parser's edits (the
            // template the agent may have set among them): the guard scans
            // both, so an edited template can't lower it.
            guardFiles() {
                const l = lib();
                if (!l) return null;
                const saved = {};
                for (const [p, b] of l.files) saved[p] = b;
                const changed = l.current ? l.changedFiles(l.current.parser.path) : [];
                if (changed.length === 0) return { saved, edited: null };
                const edited = Object.assign({}, saved);
                for (const f of changed) edited[f.path] = f.data;
                return { saved, edited };
            },
            template: () => templateEditor.getValue(),
            busy: () => (app.generate && app.generate.busy ? 'the Generate panel is running (Generate or Refine).' : ''),
            setTemplate(text) {
                // One undoable edit, as typing would be: setValue would
                // clear Monaco's undo stack.
                const model = templateEditor.getModel();
                templateEditor.pushUndoStop();
                templateEditor.executeEdits('webmcp', [{ range: model.getFullModelRange(), text }]);
                templateEditor.pushUndoStop();
                app.expandPane && app.expandPane('template');
            },
            checkSource: () => app.generate.source(),
            async results() {
                // Process returns early, leaving the last output, on an
                // empty or very short template: that is an error here.
                if (app.state.template.trim().length < 3) {
                    return { output: null, error: 'The template is empty or too short to process.', parsed: [] };
                }
                await app.process();
                const err = app.problemSources.compileError;
                // The exact texts Process parsed (its copy at parse time),
                // named as the tools name inputs: the scratch pad's tabs, or
                // the open sample (a multi-input parser's set, each capture).
                const copy = app.problemSources.inputs || {};
                const l = lib();
                let parsed;
                let samples;
                if (!l) {
                    // An input with several samples is named input/sample:
                    // its shown sample is in the output, each other one
                    // was parsed on its own (#585), with its own output.
                    const shown = app.problemSources.shownSamples || {};
                    const runs = app.problemSources.sampleRuns || [];
                    parsed = Object.entries(copy).map(([name, text]) => ({ name: shown[name] ? `${name}/${shown[name]}` : name, text }));
                    for (const r of runs) {
                        parsed.push({ name: `${r.input}/${r.sample}`, text: r.inputs[r.input] });
                    }
                    if (runs.length && !err) {
                        samples = runs.map(r => ({ name: `${r.input}/${r.sample}`, output: r.error ? null : r.output, error: r.error || '' }));
                    }
                } else if (l.current && l.current.multi_input) {
                    parsed = Object.entries(copy).map(([input, text]) => ({ name: `${l.sample}/${input}`, text }));
                } else {
                    parsed = l.sample !== null && copy[EditorInputs.DEFAULT_INPUT] !== undefined ? [{ name: l.sample, text: copy[EditorInputs.DEFAULT_INPUT] }] : [];
                }
                return samples ? { output: err ? null : app.state.lastResult, error: err || '', parsed, samples } : { output: err ? null : app.state.lastResult, error: err || '', parsed };
            },
            referenceDoc: () => app.generate.referenceDoc(),
        };
    }

    /** renderWebMCP shows the tools' state: the status bar item and the Settings section. */
    renderWebMCP() {
        const c = this.webmcp;
        const status = document.getElementById('status-webmcp');
        if (status) {
            status.hidden = !(c && c.enabled);
            status.textContent = c && c.last ? `Agent: ${c.last.tool}` : 'Agent tools on';
            status.title = c ? c.statusText() : '';
        }
        const line = document.getElementById('webmcp-status');
        if (line) {
            line.textContent = c && c.enabled ? c.statusText() : `Off. Targets the WebMCP draft of ${EditorWebMCP.TARGET.draft} in Chrome ${EditorWebMCP.TARGET.chrome}.`;
        }
        const list = document.getElementById('webmcp-blocked');
        if (!list) return;
        list.replaceChildren();
        const blocked = c && c.enabled ? c.blocked() : [];
        const scratch = !(this.library && this.library.isOpen());
        for (const b of blocked) {
            const row = document.createElement('div');
            row.className = 'webmcp-blocked-row';
            const p = document.createElement('p');
            p.textContent = `The sample guard keeps ${b.input} from the agent: ${b.findings.map(f => `${f.kind} ${f.preview} (line ${f.line})`).join(', ')}.`;
            row.appendChild(p);
            if (scratch) {
                const btn = document.createElement('button');
                btn.className = 'action-button';
                btn.textContent = `Let the agent read ${b.input} as it is`;
                btn.title = 'For this session, until the input is edited. Its text, these values included, can then leave this machine.';
                // A native confirm: an agent driving the page by clicks can't approve on its own.
                btn.addEventListener('click', () => {
                    if (window.confirm(`Let the browser agent read ${b.input} as it is? Its text, with the values the sample guard found, can leave this machine. This lasts for this session, until the input is edited.`)) {
                        this.webmcp.approve(b.input);
                    }
                });
                row.appendChild(btn);
            } else {
                for (const note of EditorWebMCP.personNotes(b.findings)) {
                    const hint = document.createElement('p');
                    hint.textContent = note;
                    row.appendChild(hint);
                }
            }
            list.appendChild(row);
        }
    }

    // ---- Which input (#566) and same-command inputs (#567) -------------

    /**
     * inputHintContext is the inputs the Output label and the Problems
     * chips name: the scratch pad's tabs, or a multi-input parser's
     * captures (with each input's command). A single-command parser's
     * samples are one input: none.
     */
    inputHintContext() {
        const tabs = this.inputTabs;
        if (!tabs) {
            return { names: [], commands: {} };
        }
        if (tabs.isCaptureMode()) {
            const entry = this.library && this.library.current;
            return { names: tabs.captures.map(c => c.name), commands: (entry && entry.inputs) || {} };
        }
        if (tabs.isSampleMode()) {
            return { names: [], commands: {} };
        }
        const names = tabs.names();
        const sampleCounts = {};
        if (typeof tabs.sampleCount === 'function') {
            for (const n of names) {
                sampleCounts[n] = tabs.sampleCount(n);
            }
        }
        return { names, commands: {}, sampleCounts };
    }

    /** updateInputViews redraws the Output pane's input label and the same-command hint. */
    updateInputViews() {
        if (!this.inputTabs || typeof EditorInputHints === 'undefined') {
            return;
        }
        this.updateOutputLabel();
        this.updateInputHint();
    }

    /**
     * updateOutputLabel says, at the top of the Output pane's Result tab,
     * which input the Input pane shows and which item of the output's list
     * is its result, in the engine's order (#566): "Input a → output item 1
     * of 2". The output holds every input's results, so the label names
     * the item, not the pane. Hidden with one input and on the other tabs
     * (Problems, the approved output). With child templates the items
     * aren't one per input, so there's no item number. Clicking it shows
     * the item.
     */
    updateOutputLabel() {
        const el = document.getElementById('output-input-label');
        if (!el || !this.inputTabs || typeof EditorInputHints === 'undefined') {
            return;
        }
        const ctx = this.inputHintContext();
        const active = this.inputTabs.activeName();
        const sm = this.state.lastSourceMap;
        const order = sm && Array.isArray(sm.TemplateNames) ? null : this.problemSources.inputOrder;
        const onResult = !this.outputTabs || this.outputTabs.current() === 'result';
        // The shown input's shown sample, when it has several (#585).
        let sample = null;
        if (ctx.sampleCounts && ctx.sampleCounts[active] > 1 && typeof this.inputTabs.sampleSets === 'function') {
            const set = this.inputTabs.sampleSets()[active];
            sample = { name: set.samples[set.active].name, index: set.active, count: set.samples.length };
        }
        const label = onResult ? EditorInputHints.outputLabel(ctx.names, active, ctx.commands, order, sample) : null;
        el.hidden = !label;
        el.textContent = label ? label.text : '';
        this.outputLabelItem = label ? label.item : null;
        const hasItem = !!label && label.item !== null;
        el.classList.toggle('has-item', hasItem);
        el.tabIndex = hasItem ? 0 : -1;
        if (hasItem) {
            el.setAttribute('role', 'button');
        } else {
            el.removeAttribute('role');
        }
        el.title = !label ? '' : label.item !== null
            ? `The output lists every input's results; ${active}'s are item ${label.item + 1}. Click to show it`
            : `The Input pane shows ${active}`;
        if (!el.dataset.wired) {
            el.dataset.wired = '1';
            el.addEventListener('click', () => this.revealOutputItem(this.outputLabelItem));
            el.addEventListener('keydown', (e) => {
                if (e.key === 'Enter' || e.key === ' ') {
                    e.preventDefault();
                    this.revealOutputItem(this.outputLabelItem);
                }
            });
        }
    }

    /**
     * revealOutputItem shows item i (0-based) of the output's list in the
     * Result tab, when the output is JSON with that item.
     */
    revealOutputItem(i) {
        if (!Number.isInteger(i) || this.state.outputFormat !== 'json' || typeof scanJSONIndex !== 'function') {
            return;
        }
        const ed = typeof getOutputEditor === 'function' ? getOutputEditor() : null;
        const model = ed && ed.getModel();
        const start = model ? scanJSONIndex(model.getValue()).itemStarts[i] : null;
        if (start) {
            this.revealOutput({ line: start.line, startColumn: start.col, endColumn: start.col + 1 });
        }
    }

    /**
     * updateInputHint shows, over the Input pane, a hint for scratch inputs
     * that look like captures of the same command
     * (EditorInputHints.sameCommandGroups): inputs are for different
     * commands or sources, and captures of one command belong together as
     * samples of one input. It offers **Move into <first> as samples**
     * (#585, moveIntoSamples: lossless, each capture one sample, its text
     * unchanged) and **Dismiss**. Only the first group not dismissed
     * shows. A dismissal is this viewer's preference, kept with the editor
     * options (saveStateToStorage), keyed by the group's input names, so
     * it lasts across reloads. Right after a move, the hint says what
     * moved and offers **Undo** until the next edit of the inputs. The
     * hint's text (#input-hint-text) is the status region, not its
     * buttons.
     */
    updateInputHint() {
        const el = document.getElementById('input-hint');
        const textEl = document.getElementById('input-hint-text');
        if (!el || !textEl) {
            return;
        }
        const tabs = this.inputTabs;
        this.dismissedInputHints = this.dismissedInputHints || new Set();
        const restore = this.sampleRestore && !tabs.isSampleMode() ? this.sampleRestore : null;
        const move = !restore && this.sampleMove && !tabs.isSampleMode() ? this.sampleMove : null;
        let group = null;
        if (!restore && !move && !tabs.isSampleMode()) {
            const inputs = this.state.inputs || {};
            const list = tabs.names().map(name => ({ name, text: inputs[name] }));
            group = EditorInputHints.sameCommandGroups(list).find(g => !this.dismissedInputHints.has(EditorInputHints.groupKey(g))) || null;
        }
        // The key holds where Restore puts each, so the text follows the inputs.
        const key = restore ? `restore:${JSON.stringify(EditorSamples.offerTargets(tabs.sampleSets(), restore.offers))}`
            : move ? `move:${EditorInputHints.groupKey(move.group)}` : group ? EditorInputHints.groupKey(group) : '';
        if (el.dataset.group === key && el.hidden === !(group || move || restore)) {
            return;
        }
        el.dataset.group = key;
        el.hidden = !(group || move || restore);
        const buttons = Array.from(el.children).filter(c => c !== textEl);
        buttons.forEach(b => b.remove());
        const button = (text, title, fn, primary) => {
            const b = document.createElement('button');
            b.type = 'button';
            b.className = primary ? 'action-button' : 'button-secondary';
            b.textContent = text;
            b.title = title;
            b.addEventListener('click', fn);
            el.append(b);
            return b;
        };
        // Keyboard focus after a button goes: the hint's first button if
        // it still shows, else the Input editor.
        const refocus = () => {
            const next = el.hidden ? null : el.querySelector && el.querySelector('button');
            if (next) {
                next.focus();
            } else if (typeof inputEditor !== 'undefined' && inputEditor && typeof inputEditor.focus === 'function') {
                inputEditor.focus();
            }
        };
        if (restore) {
            // Where Restore puts each, against the inputs as they are now
            // (it is worked out again on the click).
            const targets = EditorSamples.offerTargets(tabs.sampleSets(), restore.offers);
            const waiting = EditorSamples.pendingChars(EditorSamples.pendingOf(restore.offers));
            const heavy = waiting > GottpEditor.SAMPLES_PENDING_BUDGET ? waiting : 0;
            textEl.textContent = EditorInputHints.sampleRestoreText(restore.offers, targets, heavy);
            button('Restore', 'Put the samples back; each input keeps its current text as its shown sample', () => {
                this.restoreSamples(true);
                refocus();
            }, true);
            button('Discard', 'Forget these samples', () => {
                this.restoreSamples(false);
                refocus();
            });
            return;
        }
        if (move) {
            textEl.textContent = EditorInputHints.sampleMoveText(move.group, move.moved);
            button('Undo', `Put ${EditorInputHints.listNames(move.group)} back as separate inputs`, () => {
                this.undoSampleMove();
                refocus();
            }, true);
            button('OK', 'Keep them as samples', () => {
                this.forgetSampleMove();
                refocus();
            });
            return;
        }
        if (!group) {
            textEl.textContent = '';
            return;
        }
        textEl.textContent = EditorInputHints.sameCommandHintText(group);
        button(`Move into ${group[0]} as samples`, `Each capture becomes one sample of ${group[0]}, its text unchanged; ${EditorInputHints.listNames(group.slice(1))} go${group.length > 2 ? '' : 'es'}. You can undo it`, () => {
            this.moveIntoSamples(group);
            refocus();
        }, true);
        button('Dismiss', 'Keep them as separate inputs', () => {
            this.dismissedInputHints.delete(key);
            this.dismissedInputHints.add(key);
            this.saveStateToStorage();
            this.updateInputHint();
            refocus();
        });
    }

    /**
     * moveIntoSamples is the same-command hint's move (#585): the inputs
     * of group (tab order) become samples of the first, each capture one
     * sample with its text unchanged (EditorSamples.moveIntoSamples); the
     * other inputs go. The template isn't changed: when it routes a moved
     * input by name (input="…"), a warning says so. The hint then offers
     * Undo (undoSampleMove), which puts back the inputs exactly as they
     * were, until the next edit of the inputs.
     */
    moveIntoSamples(group) {
        const tabs = this.inputTabs;
        if (!tabs || tabs.isSampleMode()) {
            return;
        }
        const before = tabs.sampleSets();
        const active = tabs.activeName();
        let r;
        try {
            r = EditorSamples.moveIntoSamples(before, group);
        } catch (err) {
            this.showNotification(err.message, 'error');
            return;
        }
        this.applySets(r.sets, r.target);
        this.sampleMove = { before, active, group: group.slice(), moved: r.moved, target: r.target };
        this.updateInputHint();
        const routed = group.slice(1).filter(n => EditorInputs.templateMentionsInput(this.state.template, n));
        if (routed.length) {
            this.showNotification(`The template still routes input="${routed.join(', ')}", which ${routed.length === 1 ? 'is' : 'are'} now samples of ${r.target}; update it to ${r.target}`, 'warning');
        } else {
            this.showNotification(`Moved ${EditorInputHints.listNames(group.slice(1))} into ${r.target} as samples`, 'success');
        }
        if (this.state.template.trim().length >= 3) {
            this.process();
        }
    }

    /** undoSampleMove puts back the inputs a move into samples changed, exactly as they were. */
    undoSampleMove() {
        const m = this.sampleMove;
        if (!m || !this.inputTabs || this.inputTabs.isSampleMode()) {
            return;
        }
        this.sampleMove = null;
        this.applySets(m.before, m.active);
        this.updateInputHint();
        this.showNotification(`Undone: ${EditorInputHints.listNames(m.group)} are separate inputs again`, 'info');
        if (this.state.template.trim().length >= 3) {
            this.process();
        }
    }

    /** forgetSampleMove drops a move's Undo (the inputs were edited since). */
    forgetSampleMove() {
        if (this.sampleMove) {
            this.sampleMove = null;
            this.updateInputHint();
        }
    }

    /** applySets replaces the scratch pad's inputs and samples, as a tab action does. */
    applySets(sets, active) {
        this.clearInputNavigation();
        this.clearInputDecorations();
        this.movingIntoSamples = true;
        try {
            this.inputTabs.setSets(sets, active);
            this.onInputsChanged(this.inputTabs.values());
        } finally {
            this.movingIntoSamples = false;
        }
        this.buildInputNavigation();
    }

    /**
     * showProblems selects tab ('problems' or 'notes'), expanding Output if
     * it is collapsed. With no tab (the status bar), the Problems tab, or
     * the Notes tab when there are notes and no problems.
     */
    showProblems(tab) {
        this.expandPane('output');
        this.outputTabs.select(tab === 'problems' || tab === 'notes' ? tab : this.statusBarTab());
    }

    /** statusBarTab is the tab the status bar opens: Problems, or Notes when there are notes and no problems. */
    statusBarTab() {
        const tabs = EditorProblems.splitProblems(this.problems);
        return tabs.problems.length === 0 && tabs.notes.length > 0 ? 'notes' : 'problems';
    }

    expandPane(id) {
        if (this.layout && this.layout.layout && this.layout.layout.panes[id] && this.layout.layout.panes[id].collapsed) {
            this.layout.expand(id);
        }
    }

    /** revealIn moves an editor's cursor to a range and shows it. */
    revealIn(editor, line, startColumn, endColumn) {
        if (!editor) {
            return;
        }
        const model = editor.getModel();
        const l = Math.max(1, Math.min(line || 1, model.getLineCount()));
        const max = model.getLineMaxColumn(l);
        const sc = Math.max(1, Math.min(startColumn || 1, max));
        const ec = Math.max(sc, Math.min(endColumn || sc, max));
        const range = { startLineNumber: l, startColumn: sc, endLineNumber: l, endColumn: ec };
        editor.revealRangeInCenter(range);
        editor.setSelection(range);
        editor.focus();
    }

    /**
     * revealInput goes to a line and column of an input, selecting its tab
     * first. In library mode the one shown sample is the input; for a
     * multi-input parser, the input names a capture of the open set.
     */
    revealInput(input, line, column = 1, sample) {
        this.expandPane('input');
        const tabs = this.inputTabs;
        if (tabs && input && sample && typeof tabs.hasSample === 'function' && tabs.hasSample(input, sample)) {
            // A sample of a scratch input (#585): its tab, then the sample.
            if (input !== tabs.activeName()) {
                tabs.select(input);
            }
            tabs.selectSample(sample, input);
        } else if (tabs && input && input !== tabs.activeName() && tabs.hasTab(input)) {
            tabs.select(input);
        }
        this.revealIn(typeof inputEditor !== 'undefined' ? inputEditor : null, line, column, column);
    }

    revealTemplateLine(line) {
        this.expandPane('template');
        this.revealIn(typeof templateEditor !== 'undefined' ? templateEditor : null, line, 1, 1);
    }

    /** revealOutput selects a range of the Result tab's output. */
    revealOutput(range) {
        this.expandPane('output');
        this.outputTabs.select('result');
        this.revealIn(typeof getOutputEditor === 'function' ? getOutputEditor() : null, range.line, range.startColumn, range.endColumn);
    }

    /**
     * renderOutputMarkers puts a wavy marker on the output value of each
     * YANG problem and each difference from the approved output, in JSON
     * and YAML. A YANG marker's hover links to the input line. Table and
     * CSV have none, and with a library open there are no YANG markers
     * (its verdict is the engine's), only the differences.
     */
    renderOutputMarkers() {
        const ed = typeof getOutputEditor === 'function' ? getOutputEditor() : null;
        if (!ed || typeof monaco === 'undefined') {
            return;
        }
        const model = ed.getModel();
        const P = EditorProblems;
        const format = this.state.outputFormat;
        const text = this.outputText();
        const markers = [];
        const decorations = [];
        if (text !== null && (format === 'json' || format === 'yaml')) {
            const libraryOpen = !!(this.library && this.library.isOpen());
            const ctx = { sourceMap: this.problemSources.sourceMap, inputNames: Object.keys(this.problemSources.inputs || {}), inputOrder: this.problemSources.inputOrder };
            const linkable = typeof monaco.editor.registerCommand === 'function';
            for (const p of this.problems) {
                let range = null;
                let message = '';
                if (p.kind === 'yang' && !libraryOpen) {
                    range = P.outputRange(p, text, format, ctx);
                    message = `${p.field ? p.field + ': ' : ''}${p.message}`;
                } else if (p.kind === 'diff') {
                    range = P.diffRange(p, text, format);
                    message = p.detail || p.message;
                }
                if (!range) {
                    continue;
                }
                const r = { startLineNumber: range.line, startColumn: range.startColumn, endLineNumber: range.line, endColumn: range.endColumn };
                markers.push(Object.assign({
                    severity: p.severity === 'error' ? monaco.MarkerSeverity.Error : monaco.MarkerSeverity.Warning,
                    message,
                    source: p.kind === 'diff' ? 'approved output' : 'YANG',
                }, r));
                if (p.kind === 'yang' && p.input && p.line) {
                    const c = p.column || 1;
                    const label = `Show input ${escapeMarkdown(p.input)} line ${p.line}, column ${c}`;
                    const value = linkable
                        ? `[${label}](command:gottp.revealInput?${encodeURIComponent(JSON.stringify([p.input, p.line, c])).replace(/\(/g, '%28').replace(/\)/g, '%29')})`
                        : label;
                    decorations.push({ range: r, options: { hoverMessage: { value, isTrusted: true } } });
                }
            }
        }
        monaco.editor.setModelMarkers(model, 'gottp-problems', markers);
        this.problemDecorations = ed.deltaDecorations(this.problemDecorations || [], decorations);
    }

    // Keyboard Shortcuts
    setupKeyboardShortcuts() {
        // Ctrl/Cmd+K (the command palette) and Esc for the palette and the
        // menus, in the capture phase so they work with focus in Monaco.
        window.addEventListener('keydown', (e) => this.shell.onKeyDown(e), true);
        document.addEventListener('keydown', (e) => {
            const isMac = navigator.platform.toUpperCase().indexOf('MAC') >= 0;
            const ctrlKey = isMac ? e.metaKey : e.ctrlKey;
            
            // Ctrl/Cmd + Enter: Process
            if (ctrlKey && e.key === 'Enter') {
                e.preventDefault();
                this.process();
            }
            
            // Ctrl/Cmd + L: Load example
            if (ctrlKey && e.key === 'l') {
                e.preventDefault();
                this.showExampleModal();
            }
            
            // Escape: Close modals
            if (e.key === 'Escape') {
                document.querySelectorAll('.modal.active').forEach(modal => {
                    this.closeModal(modal.id);
                });
            }
        });
    }
}

/** The storage key of the inputs' samples' backup (#585 review S1), which pages from before sample sets never write. */
GottpEditor.SAMPLES_BACKUP_KEY = 'gottp-input-samples';

/**
 * How many characters of samples waiting for an answer the bar lets pass
 * without saying they take a lot of storage (#585 review N2). They are
 * kept whatever their size, until answered.
 */
GottpEditor.SAMPLES_PENDING_BUDGET = 1000000;

// Initialize app when DOM is ready
let app = null;
if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', () => {
        app = new GottpEditor();
    });
} else {
    app = new GottpEditor();
}

