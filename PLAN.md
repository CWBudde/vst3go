# VST3Go TODO

## Repo Boundary

- [x] Keep `vst3go` scoped as the VST3 binding/runtime layer.
- [x] Move DSP packages, showcase plugins, and synth-product planning out to `synthkit`.
- [x] Rename the module to `github.com/cwbudde/vst3go`.
- [x] Update the README to state that this fork intentionally differs from the original project.
- [x] Review the retained package boundary once more.
  - [x] `pkg/vst3`
  - [x] `pkg/plugin`
  - [x] `pkg/midi`
  - [x] `pkg/framework/{bus,param,plugin,process,state}`
  - [x] Confirm no higher-level audio/product concerns have drifted back in.

## Rules

- [x] Keep the C bridge minimal and direct.
- [x] Keep business logic in Go rather than in C.
- [ ] Write every plugin editor in Go, existing and new, on `pkg/ui/native`
      and `pkg/ui/editorkit`. C and Objective-C stay only in the VST3 bridge,
      in hosted third-party code and in the fake host harnesses under
      `testdata`. [Editor C removal](#788-editor-c-removal) tracks the
      editors that still carry C.
- [x] Keep DSP and product-specific logic out of this repo.
- [x] Keep example/showcase plugin ownership out of this repo.
- [x] Keep these rules reflected in docs and future planning updates.

## Current Baseline

- [x] Plugin implementations can import `pkg/plugin/cbridge` instead of including bridge code directly.
- [x] Core runtime packages exist for buses, parameters, process context, state, MIDI/events, plugin runtime, and VST3 bindings.
- [x] Sample-accurate parameter automation is implemented.
- [x] MIDI/event handling is implemented.
- [x] Advanced bus support is implemented.
- [x] Parameter IDs are standardized around typed `uint32` constants with `ParamXxx` naming.
- [x] Most runtime reset paths are in place on deactivation.
- [x] `go test ./pkg/...` passes after the split and module rename.
- [x] Clean up the remaining bridge warning.
  - [x] Address the `const` qualifier mismatch around `GoCreateInstance` in `bridge.c` / `bridge.h`.

## Phase 1: Runtime API Cleanup

- [x] Resolve naming inconsistencies.
  - [x] Eliminate duplicate constant spellings and casing variants by making `ResultOK` canonical and keeping aliases compatibility-only.
  - [x] Standardize normalized/plain parameter naming semantics by adding explicit `GetNormalized`/`SetNormalized` and `GetPlain`/`SetPlain` accessors.
  - [x] Standardize canonical bus configuration entry points by adding primary constructors such as `Stereo`, `Mono`, `EffectStereo`, `Generator`, and `MIDIEffect`.
  - Residual, tracked in Phase 4: the four `Parameter` alias pairs still carry no
    `// Deprecated:` marker, and the runtime itself still calls the alias form in
    `process/context.go` and `param/smoother.go`.
- [x] Clarify interface hierarchy.
  - [x] Document the relationships between plugin, processor, and optional stateful processor behavior in code comments.
  - [x] Keep optional interfaces explicit rather than implicit.
- [x] Tighten parameter and registry APIs.
  - [x] Audit and clean up the obvious unsafe parameter access patterns in retained runtime code.
  - [x] Prefer checked access where nil is possible by adding safe registry helpers such as `GetOK`, `Has`, `GetNormalized`, and `GetPlain`.
  - [x] Clarify duplicate-registration behavior and failure modes by making `Registry.Add` fail explicitly on duplicate IDs.
- [x] Tighten error handling.
  - [x] Replace silent failures where normal error returns are appropriate in the state/registry layer.
  - [x] Wrap errors with useful context in state save/load and core runtime setup paths.
  - Sentinels now exist in `param/errors.go` and `state/manager.go`
    (`ErrDuplicateID`, `ErrDuplicateName`, `ErrNilRegistry`, `ErrInvalidFormat`,
    `ErrUnsupportedVersion`, `ErrNoCustomLoader`), and save/load wraps every
    failure with the operation and the parameter it was on.

## Phase 2: Runtime Architecture Hardening

- [x] Reassess package boundaries.
  - [x] Keep VST3-facing code, bridge glue, and generic runtime primitives clearly separated.
  - [x] Remove mixed-responsibility code where low-level and higher-level concerns are entangled.
- [x] Review lifecycle behavior.
  - [x] Audit `SetActive(false)` and related reset behavior in retained runtime code.
  - [x] Ensure state, parameter, and event handling reset deterministically in retained runtime paths.
- [x] Review process-layer structure.
  - [x] Refactor oversized runtime processing functions where readability is poor.
  - [x] Split transport updates, buffer mapping, and automation collection into smaller runtime helpers.
- [x] Keep helper abstractions honest.
  - [x] Only add base helpers if they reduce boilerplate without hiding core VST3 mechanics.

## Phase 3: Testing, Validation, And Performance

Coverage went from 34.3% to 62.1% overall. `golangci-lint` went from 104 issues
to 0, and `go vet ./...` is clean for the first time.

- [x] Expand automated coverage for retained packages.
  - [x] `pkg/framework/param` (58.6% -> 67.5%)
  - [x] `pkg/framework/process` (24.6% -> 94.9%)
  - [x] `pkg/framework/state` (58.3% -> 83.8%)
  - [x] `pkg/midi` (64.8% -> 96.9%)
  - [x] `pkg/plugin` where practical (no test files -> 17.3%; the cgo entry
        points are covered end-to-end by the smoke test and the validator
        instead, neither of which reports Go coverage)
  - [x] `pkg/vst3` (0.0% -> 80.0%), unblocked by the new in-memory `IBStream`
  - [x] `pkg/framework/plugin` (22.2% -> 100%)
- [x] Add race-detector coverage where thread-safety assumptions are non-trivial.
  - [x] `EventQueue` under concurrent writer/reader/mutator.
  - [x] `Smoother.SetTarget` (control thread) against `Next` (audio thread).
  - [x] `SetBusActive` against audio-thread bus reads.
  - [x] `state.Manager.Save` against concurrent parameter registration.
- [x] Keep allocation-sensitive paths measurable.
  - [x] Benchmark process-context internals.
  - [x] Benchmark runtime hot paths where useful. `testing.AllocsPerRun`
        asserts 0 allocations for the `Context` audio path, `getComponent`,
        `processChunk`, `processSampleAccurate` (both with and without MIDI),
        MIDI event construction and range reads, note frequency conversion,
        and the smoother's per-sample advance.
  - [x] Revisit fixed-size internal buffers where limits may be too rigid. The
        128-entry automation buffer now scales with the block size and
        coalesces on overflow instead of silently dropping changes.
  - [x] `midi.Event` is now a concrete tagged struct rather than an interface,
        so events no longer box once each per block. The audio path is
        allocation-free end to end; `TestProcessSampleAccurateWithEventsDoesNotAllocate`
        pins it with a block carrying 32 MIDI events.
        `process.Context.ProcessEvents` also collects into a retained scratch
        instead of allocating a snapshot.
- [x] Keep validation expectations explicit.
  - [x] Define minimal validation expectations for the runtime layer itself.
        `test/smoke` builds a real `c-shared` module and drives it from C
        (`go test -tags smoke ./test/smoke/...`), covering the factory
        lifecycle, IID dispatch, refcount release/re-acquire and a multi-bus
        `process()` call. Run in CI.
  - [x] Steinberg's `validator` runs in CI on top of the smoke test
        (`go test -tags validator ./test/smoke/...`): 47 conformance tests, 0
        failures. The validator is built from a pinned SDK commit and cached;
        the test skips when no validator is available, so contributors without
        the C++ SDK are not blocked.
  - [x] `docs/validation.md` records what this repo validates and what
        downstream repos such as `synthkit` must validate on their own:
        the validator against their _own_ bus/parameter topology, allocation
        guards on their DSP, DSP correctness, custom preset-payload
        compatibility, and real-host testing.
- [x] Add CI (`.github/workflows/ci.yml`): build/vet/`-race` on Linux and
      macOS, golangci-lint, gofmt, a `-Werror` C bridge compile, the smoke
      test, and the Steinberg validator.

## Phase 4: Documentation And Consumer Experience

- [x] Document retained scope clearly.
  - [x] State the split boundary in README and PLAN.
  - [x] The README's "Scope" and "Companion Repo" sections list what belongs
        here against what `synthkit` owns.
- [x] Improve API documentation.
  - [x] package-level docs — `pkg/vst3/doc.go` now covers the binding layer,
        its untrusted-input caps, and the cgo constraint on tests.
  - [x] lifecycle expectations — `pkg/plugin`'s package doc tabulates the host
        call order against the hooks it invokes, and calls out the two traps:
        `Initialize` runs twice (the first time with a placeholder 48 kHz rate,
        the real one arriving with `SetupProcessing`), and there is no
        `Terminate` hook, so `SetActive(false)` is where teardown belongs. Which
        hook may allocate is stated per method.
  - [x] thread-safety guarantees — `pkg/plugin`, `pkg/framework/param`,
        `pkg/framework/process`, `pkg/framework/bus`, `pkg/midi` and `pkg/vst3`
        each have a Threading section splitting their surface into
        audio-thread-safe, control-thread-only, and both. Notable correction
        captured while writing it: `param.Registry` _is_ mutex-guarded, so it is
        memory-safe but still wrong for the audio thread (a lookup can block on
        the control thread, and `All` allocates) — resolve `*Parameter` pointers
        during setup and hold them.
  - [x] state/persistence expectations — `pkg/framework/state` documents the v2
        wire format field by field, the v1/v2 compatibility direction, why
        values are stored normalized (so ranges can change without invalidating
        presets) and why parameter IDs must therefore be stable, and what a
        custom payload has to guarantee on its own.
- [x] Add migration guidance for the fork.
  - [x] Clarify intentional differences from the original project.
  - [x] Clarify the new module path.
  - [x] Document how downstream repos should consume this fork once versions are
        tagged — `docs/migration.md`, plus a README section.
  - [x] **Open problem found while writing that:** a tagged release is not
        `go get`-able. `include/vst3` is a git submodule, submodule content is
        absent from what the module proxy serves, and every cgo package then
        fails on a missing `vst3_c_api.h` (verified against `git archive HEAD`).
        `CGO_CFLAGS` cannot paper over it: the header is included by relative
        path from several directory depths, so no single `-I` satisfies all of
        them. Documented as a `replace`-directive workaround for now. Deciding
        the real fix — vendor the header and accept the licensing implication,
        generate a shim header at build time, or accept checkout-only
        consumption — belongs to Phase 8 release scope.

        Decided: vendor it. The header is now three regular files in
            `include/vst3`, and the same `git archive` check that found the problem
            confirms the fix — a source-only tree compiles every cgo package. The
            licensing implication is accepted explicitly rather than in passing:
            redistribution is permitted only by Steinberg's GPLv3 alternative, since
            the proprietary license forbids distributing the SDK in parts without a
            signed agreement, so the copy this repository hands out is GPLv3.
            `LICENSE`'s third-party notice says so, and says what it does not change
            — a plug-in built against these headers was always a combined work, on
            exactly these terms. Taking the GPLv3 route also means shipping the
            GPLv3: section 4 requires whoever conveys the work to give recipients a
            copy of the License, and a URL is not a copy, so the full text is in
            `COPYING`. The shim-header option was not taken: hand-writing
            the declarations avoids redistribution but makes an ABI mistake a silent
            memory-layout bug instead of a compile error, which is a poor trade for
            a runtime whose whole job is matching a host's vtable layout.

- [x] Add a `LICENSE` file and state the Steinberg dual-license implication for
      distributed binaries.
- [x] Write the breaking-change notes for downstream consumers. All three are
      now in `docs/migration.md`, with the migration table for each:
  - [x] Preset format: `state` now writes v2 (length-prefixed custom payload).
        v1 presets still load; v2 cannot be read by older builds.
  - [x] `midi.Event`: the per-message types (`NoteOnEvent`, `ControlChangeEvent`,
        …) and `BaseEvent` are gone, replaced by one `midi.Event` struct with
        constructors (`NewNoteOn`, …) and type-guarded accessors (`Note`,
        `Velocity`, `Controller`, …). `EventQueue.OffsetEvents` no longer returns
        an error. Code that type-switched on events switches on `Event.Type`.
        The notes flag that the accessors return zero rather than panicking on a
        mismatched type, so a missed case in a rewritten type switch is silent.
  - [x] `BypassParameter` now sets `IsBypass`, and VST3 permits only one such
        parameter per plugin. `RegisterCompressorControls` ("Auto Gain") and
        `RegisterEQBand` ("Band N Enable") were switched to plain `Choice`.
- [x] Mark the deprecated `Parameter` aliases. `GetValue`/`SetValue`/
      `GetPlainValue`/`SetPlainValue` now carry `// Deprecated:` markers, the two
      internal callers (`process/context.go`, `param/smoother.go`) use the
      canonical forms, and the tests moved with them — the aliases keep a
      dedicated `TestDeprecatedAliases` that pins them to their replacements.
      Closes the residual noted under Phase 1.
- [x] Keep build and validation instructions accurate for the retained runtime
      repo. The README's Development section now covers `just` targets, both
      tagged test suites, and links `docs/validation.md`.

## Phase 5: Cross-Platform Windows Support

The headline finding: `GetPluginFactory` was never exported from the Windows
DLL, and nothing in the build said so. For a `c-shared` build the Go linker
generates a `.def` file whose `EXPORTS` section is built solely from `//export`
symbols and passes it to `ld`, which then exports exactly that set — a C-side
`__declspec(dllexport)` is dropped without a diagnostic. The module compiled,
linked and loaded, and every host would have rejected it as invalid.

- [x] Update the build system for Windows.
  - [x] Detect Windows cleanly.
  - [x] Produce the correct library format and bundle layout. `pkg/bundle` now
        owns the bundle layout for all three platforms — including the detail
        that the Windows binary keeps the `.vst3` extension rather than `.dll`,
        and the `x86_64-win`/`arm64-win` subdirectory names. The validator test
        consumes it instead of carrying its own copy of the table, so the two
        cannot drift.
  - [x] `just build-windows`, `just test-smoke` and `just test-validator`
        recipes; the first cross-builds with MinGW-w64.
- [x] Extend the bridge for Windows entry points.
  - [x] Add required DLL entry handling. `InitDll`/`ExitDll` on Windows,
        `bundleEntry`/`bundleExit` on macOS (which were missing entirely — only
        Linux had an entry pair), `ModuleEntry`/`ModuleExit` on Linux.
  - [x] Export `GetPluginFactory` — see above. It and the entry pairs are now
        Go `//export` functions in `pkg/plugin/cbridge`, because that is the
        only export mechanism that reaches the export table on all three
        platforms.
- [x] Review platform-specific CGO directives.
  - [x] Add Windows-specific flags only where necessary. None were: the DLL
        imports only `KERNEL32.dll` and `msvcrt.dll`, so no `-static-libgcc`
        style flags are needed. A test pins that, since picking up
        `libwinpthread-1.dll` would only fail on a user's machine.
  - [x] Minimize platform divergence. Net negative: moving the entry points to
        Go removed every `#ifdef` from `bridge/bridge.c`, and the platform
        split is now three small build-tagged Go files.
- [x] Validate on real toolchains and hosts.
  - [x] Start with MinGW-w64. The cross-built `windows/amd64` module was run
        end to end under Wine against the existing C driver: factory lifecycle,
        IID dispatch, refcount release/re-acquire and a multi-bus `process()`
        call, 20/20 assertions.
  - [x] Keep MSVC as a later enhancement if justified. Not justified: cgo
        cannot drive MSVC, and nothing here needs it. Recorded as a
        non-goal in `docs/windows.md`.
  - [x] `test/smoke/exports_test.go` reads the real export table out of the
        built module (PE, ELF and Mach-O) and asserts the host-visible entry
        points are present. The Windows half is a cross-build, so it runs from
        the Linux CI runner and does not depend on a Windows host.
  - [x] CI: `windows-latest` added to the build matrix and to the smoke-test
        job; the C bridge is now also compiled `-Werror` with MinGW-w64,
        because `SMTG_STDMETHODCALLTYPE` is `__stdcall` there and empty
        elsewhere.
  - Not covered: Steinberg's `validator` on Windows (it has run on Linux in CI,
    and against all ports on Linux and macOS arm64 in the 2026-11-26 stress
    test), any real DAW on Windows, and `windows/arm64`, which has a bundle
    layout but no CI build.
    `windows/386` is refused outright — the SDK's `PLUGIN_API` is `__stdcall`
    there and cgo emits `cdecl` for `//export`.
- [x] Capture Windows-specific risks. All in `docs/windows.md`.
  - [x] Shared-library behavior with Go: the runtime has no teardown path, so
        `FreeLibrary` does not restore a clean process and hosts that unload
        and reload during a scan can crash; each loaded plug-in carries its own
        runtime, GC and threads; the runtime installs a process-wide vectored
        exception handler that also sees the host's and other plug-ins'
        exceptions.
  - [x] Scheduler differences: coarser default timer resolution, and Go threads
        do not register with MMCSS, so the audio callback does not get the
        priority class a native audio thread would ask for.
  - [x] File locking and reload friction: Windows locks a loaded DLL, so the
        development loop is build → close host → install → reopen, not
        build-over-the-top.
  - [x] Path-length edge cases: `MAX_PATH` is 260 and the bundle layout is deep.

## Phase 6: Runtime prerequisites for the pcjv.de ports

The product catalog and per-family Delphi references live in
[`vst3go-plugins`](../vst3go-plugins/CATALOG.md). Keep product implementations
there and reusable DSP in the sibling `algo-*` libraries.

### 6.0 Multiple classes per bundle

- [x] Extend the single-plugin factory in `pkg/plugin/wrapper.go` to enumerate
      classes in a stable order and construct the processor for the requested CID.
      Preserve single-class registration. Test unknown IDs, multiple live instances,
      isolation of state and parameters, and discovery of every class in a bundle.

### 6.1 Native editor and host automation

- [ ] Implement the controller's `createView` and the `IPlugView` lifecycle
      for supported native host windows. Exercise attach, remove, reopen, resize,
      focus, keyboard input and display scaling in real hosts. Keep the generic
      host editor available for originals without a custom view.
  - [x] Implement the optional editor bridge and cover lifecycle, input,
        scaling and generic-editor fallback in the C host fixture.
  - [x] Exercise native X11 attach, remove, reopen, resize and 2× scaling in
        REAPER 7.86.
  - [x] Click the EeeekU graph in REAPER on Linux and verify a keyboard
        gesture changes the host-visible frequency from 500 to 520 Hz.
  - [x] Exercise HWND attach, remove, reopen and 1.5× scaling in Win64
        REAPER 7.86 under Wine. Pin the Go DLL through host unload.
  - [x] pluginval (strictness 10, Linux, Xvfb) opened and automated the
        editor of every loadable class without a failure: 218 classes in 122
        bundles, including the 13 projects with custom X11 editors.
  - [x] Implement the macOS `NSView` child in the host's parent view.
        Barberpole Tuner, Bode Frequency Shifter, Compander, Sigma Delta,
        Simple Delay, Simple Gate, Simple Limiter, Simple Sine Synth, Stk
        Echo, Stk PitchShift, Tiny-Q, TunaBUG and VST Host Opcode Logger
        cross-link on arm64 and amd64.
        AppKit handles Retina backing scale while the host uses logical points.
        Product coverage and native evidence are tracked in Section 7.8.
  - [ ] Run the native Windows and macOS editor checks, including focus and
        keyboard interaction.
- [x] Wire editor gestures through the retained component handler
      (begin, perform, end). Send host automation and preset changes back to the
      editor. Deliver meters and plots without locking or allocating on the audio
      thread. Exercise two open instances and close a view during playback.
- [x] Keep skins, fonts, knob strips, control layout and product-specific
      drawing in the companion repo. Validate its editor with a real port.
- [ ] Use the native view support to deliver the per-class
      [original editor parity work](#78-original-editor-parity).
- [ ] Provide the native editor layer in pure Go so that editors need no C:
      `pkg/ui/native` (window, presentation, input, capture, cursors,
      clipboard, popup surfaces, native menus and dialogs), `pkg/ui/uitimer`
      (UI timers where the frame has no `IRunLoop`) and `pkg/ui/editorkit`
      (view lifecycle, scaling, parameter gestures, filmstrips).
      [Editor C removal](#788-editor-c-removal) tracks the companion side.
  - [x] X11 backend over xgb with pixel, input, capture, clipboard, popup and
        destroyed-parent tests under Xvfb at depths 24 and 16.
  - [x] `editorkit` with lifecycle, scaling and reentrancy tests, and a
        c-shared smoke fixture driven by `test/smoke/testdata/native_host.c`.
  - [x] Windows backend over `golang.org/x/sys/windows`. Its integration
        tests and the native smoke sequence pass under Wine 11.
  - [ ] Confirm the Windows backend and smoke test on the `windows-latest`
        CI runners.
  - [x] macOS backend over purego and the Objective-C runtime.
        `cocoa_darwin_test.go` passes on an arm64 Mac (macOS 27, cgo on and
        off), and the native smoke host (`native_host.c` compiled as
        Objective-C) passes there with byte-exact sRGB pixels, the drag
        gesture, uitimer repaints, scaling and reattach.
  - [ ] Run the Cocoa tests as amd64: no Rosetta on the test Mac; the
        `macos-latest` build job runs them under Rosetta.
  - [x] Run `pkg/ui` under Xvfb at depth 24 and 16, the native smoke test
        under Xvfb, on Windows and on macOS, and cross-vet the backends in CI.

### 6.2 Processing and host contracts

- [x] Exercise existing bus negotiation with optional sidechains, mono,
      stereo, quad and 5.1 arrangements. Verify routing with channel-isolated
      impulses, sidechain disconnect/reconnect and inactive buses.
- [x] Verify latency and tail reporting for lookahead, FIR, convolution and
      feedback. Support host notification when latency changes, and check delay
      compensation across reconfiguration and preset restore.
  - [x] Exercise retained-handler latency notifications from the editor and
        on processor-state restore in the C host fixture.
  - [x] Let processors react to direct controller and editor parameter
        writes on the UI thread. Verify same-value writes and keep
        sample-offset automation on its existing path.
  - [x] Verify 238 direct controller latency restarts with Linear Phase
        Butterworth and live REAPER compensation for both filter classes.
  - [x] Verify sample-exact delay compensation after reopening a delay probe
        at 48 and 96 kHz in REAPER 7.86.
  - [x] Verify the Lookahead Limiter delay and tail. Reopen and render
        16- and 258-sample settings with sample-exact compensation in REAPER.
  - [x] Measure 768-sample latency and 1023-sample tail on Linear Phase HP
        and LP. Check compensation after reopening at 48 and 96 kHz.
  - [x] Verify ConvoFXLite latency and tails and reopen compensated projects
        with 64, 2048 and 65536 samples of delay in REAPER.
  - [x] Verify zero latency and no audio tail in Simple Feedback Compressor.
        Reopen settings and render the impulse at frame zero in REAPER.
- [x] Check sample-offset MIDI and automation across block boundaries, bypass
      and transport reset.
  - [x] Resolve the smoothing contract before a port relies on it. The DSP
        caller advances each smoother once per sample frame.
  - [x] Send notes from the first event output bus to the host. Verify
        sample offsets across automation chunks and inactive bus handling.
  - [x] Expose optional MIDI controller assignments and verify repeated
        mapped parameter values at their sample offsets on Linux and Win64/Wine.
  - [x] Reserve optional dense event output capacity before processing.
        Verify Audio2Midi Trigger emits all 2,046 events in its busiest
        tested block without allocating.
- [x] Test the Sidechain Compressor with a loaded detector plugin in the
      original nested processing path, including reconfiguration and saved state.
  - [x] Forward host processing start and stop independently of activation so
        a nested detector can receive both lifecycle transitions.
  - [x] Forward final component teardown to processors that own nested modules.
  - [x] Compare the original and the port using matching Windows and Linux
        builds of the same VST2 detector. Reopen both Linux instances with
        their saved child state in REAPER.

### 6.3 Programs, state and host validation

- [x] Support factory program enumeration and selection where the Delphi
      product supplies programs. Preserve parameter IDs, units, display curves and
      defaults. Round-trip processor and editor state in a saved host session.
  - [x] Verify root-unit program lists, selection, sample offsets and separate
        processor and editor state through the runtime and C host fixture.
  - [x] Support the original DAV logarithmic normalization for continuous
        controls such as Electri-Q frequency and bandwidth.
  - [x] Save and reopen EeeekU factory programs and edited parameters in
        REAPER 7.86.
  - [x] Reopen the EeeekU session in a fresh REAPER process and verify
        independent selected-band editor state in the two live instances.
  - [x] Preserve editable factory slots in Graphic EQ, Noname EQ, Lookahead
        Limiter and Simple Sample Delay. Switch and restore edits in REAPER.
- [ ] Validate the affected runtime interfaces using the C host smoke tests
      and Steinberg validator. Repeat in a real host with a family bundle,
      an instrument, a sidechain and a native editor before declaring coverage.
  - [x] Run the C host suite and Steinberg Validator 3.7.2 on Linux. In REAPER
        7.86, load a three-class test bundle with a sidechain, instrument and
        X11 editor, reopen its session, and compare the sidechain impulse render.
  - [x] Verify the EeeekU family with native editors and the Sidechain
        Compressor with a native VST2 detector in REAPER on Linux.
  - [x] Verify Simple Sine Synth as an instrument in REAPER on Linux. Check
        its keyboard, voice timing, playback reopen and saved state.
  - [ ] Repeat port validation on the remaining supported platforms.
    - [x] macOS arm64 (macOS 27.2): built, ad-hoc signed and validated all 132
          projects with the Steinberg validator and pluginval. Results match
          Linux apart from Party-Delay (see 7.7).
    - [ ] Windows x64 on native Windows.

## Phase 7: Faithful pcjv.de VST3 ports

Use the [product checklist](../vst3go-plugins/CATALOG.md) for the full
inventory, editions and outstanding identification work. Each family owns its
parameters, programs, original editor references and audio comparisons in
`../vst3go-plugins/plugins/<category>/<product>/`.

### 7.1 Filters and equalizers

- [ ] Port EQs, pass filters, crossovers and linear-phase variants. Compare
      impulse responses, magnitude, phase, channel summation and reported latency.
      Check response plots against the actual output at the same control settings.
  - [x] Record released, retained and gated editions for all 30 filter and
        equalizer entries. Verify audio and recall for the usable paths.
  - [ ] Complete the remaining live transitions, response displays,
        commercial references, editor and native host checks by product.

#### Equalizers

- [ ] [EeeekU](../vst3go-plugins/plugins/eq/eeeeku/README.md)
  - [x] Implement stereo and mono RBJ and factory programs. Compare 180
        impulse renders across the three released binaries and verify
        parameter state after reopening a REAPER project.
  - [x] Implement the source-defined Orfanidis mode on channel zero. The
        companion pins the tested revisions from [algo-dsp PR #43](https://github.com/CWBudde/algo-dsp/pull/43)
        and [PR #44](https://github.com/CWBudde/algo-dsp/pull/44).
  - [x] Verify RBJ complex response and harmonics at three rates and three
        input levels. Verify Linux editor controls, 2× scaling and playback
        reopen in REAPER.
  - [x] Reopen both native Windows editors and saved state in Win64 REAPER
        under Wine. Verify keyboard, focus and 2× resize in the C fixture.
  - [ ] Finish native Windows and macOS host checks and compare the released
        Orfanidis response when a reference mode can be selected.
- [ ] [Electri-Q](../vst3go-plugins/plugins/eq/electri-q/README.md)
  - [ ] Commercial edition
    - [ ] Establish exact source correspondence and capture the final 1.8.8
          release with an existing authorized license.
  - [ ] Posihfopit edition
    - [x] Measure all 32 released programs and 64-band state restore.
          Compare 154 reference renders for the verified filter paths.
    - [x] Match all 32 untouched factory programs in 192 additional renders.
          Verify the seven-mode, 19-selector pilot and variable-band state in REAPER.
    - [x] Match 2,106 renders through all nine modes and 39 selectors. Reopen
          a project from the earlier pilot and save the expanded controls.
    - [x] Verify all 80 retained selectors across the nine modes. Match 4,308
          finite captures and keep the 60 dB/oct lowpass finite in the two
          British modes where the original returned NaNs. Reopen both the
          earlier selector state and the newly edited slope in REAPER.
    - [x] Capture the original 619 × 300 main editor and Overview.
          Verify graph editing and the 32-program native bank callback.
    - [ ] Confirm reuse permission and bank distribution or supply
          authorized external data. Complete Phase 7.8 editors and
          test additional native host platforms.
- [ ] [Graphic EQ](../vst3go-plugins/plugins/eq/graphic-eq/README.md)
  - [x] Compare all 22 band controls and channel isolation across 207 audible
        release captures. Reopen the stereo program and edits in REAPER.
  - [ ] Verify the custom editor, older program import and remaining hosts.
- [ ] [Noname EQ](../vst3go-plugins/plugins/eq/noname-eq/README.md)
  - [ ] Original
    - [x] Compare all eight filter types and both rate setup orders in 153
          float32 stereo renders. Reopen an edited Init program in REAPER.
    - [ ] Check the older binary, mono and float64 paths, and native editor.
  - [ ] Split and oversampled edition
    - [x] Capture seven programs and the two EQ parameter groups in both
          distinct split release binaries.
    - [x] Compare the nine SNEQ 1100 modes at three rates and two block sizes.
          Verify the seven editable slots and reopen a 2× Spin session in REAPER.
    - [x] Match 2,088 SNo2 and SNEQ renders across factors 1–16, including
          timed modulation and the early oscillator's suspend/resume phase.
          Verify high-factor REAPER projects and sample-offset queues.
    - [x] Compare the two standalone and both split layouts. Verify
          the six live snapshots and the audible Single-mode A/B selector.
    - [ ] Resolve exact editor behavior and reuse in Phase 7.8.
          Verify additional native hosts.
- [ ] [Parametri-Q (lite)](../vst3go-plugins/plugins/eq/parametri-q-lite/README.md)
  - [x] Match 249 January 2010 release cases, including selector order and
        running edits. Verify the four slots and reopen an edited project.
  - [x] Capture the distinct January and February Win32 editors.
        Verify the headless Win64 edition and licensed artwork. Port
        the January HWND with the original graph behavior and live peak meter.
  - [ ] Verify the earlier ZIP's distinct transitions, public float64
        processing and other native hosts. Finish Phase 7.8 editors.
- [ ] [ParametricEQ](../vst3go-plugins/plugins/eq/parametriceq/README.md)
  - [x] Confirm 63 no-write cases in the published x64 callback. Compare
        the audible checkout PE32 build against the later Lite baseline.
  - [x] Port the retained headless PE32 edition and match 135 release and
        checkout captures. Reopen blank and edited slots in REAPER.
  - [ ] Verify other platforms and obtain an audible published x64 baseline.
- [ ] [Posihfopit](../vst3go-plugins/plugins/eq/posihfopit/README.md)
  - [ ] Original Posihfopit
    - [x] Match the released processing modes, filter detents, editable
          programs and variable band count. Reopen edited state in REAPER.
    - [ ] Verify the graph, FFT and skin controls, native VST2 chunk import
          and additional native hosts.
  - [ ] Armyfopit
    - [x] Compare 189 release renders across all eight programs, three input
          levels and timed controls. Reopen independently edited slots in REAPER.
    - [ ] Verify the original graphical editor, alternate coefficient design
          and additional native hosts.
  - [x] Match Smallifopit 4-band mono and stereo DSP and editable programs.
  - [x] Match Smallifopit 8-band mono and stereo DSP and editable programs.
  - [x] Reproduce 2784 renders across both releases and the four shell classes,
        including running edits. Reopen the six-class bundle in Linux REAPER.
  - [x] Capture all three original standalones and eight shell editors.
        Verify the later editions' shared overview, EQ drags and Armyfopit reset.
  - [ ] Complete Phase 7.8 editors and test the remaining native hosts.
- [ ] [Pushtec 5+1A](../vst3go-plugins/plugins/eq/pushtec-5-1a/README.md)
  - [x] Confirm attribution and the original archive's redistribution terms.
  - [ ] Obtain the contributors' VST3 port authorization.
- [ ] [Soul EQ](../vst3go-plugins/plugins/eq/soul-eq/README.md)
  - [x] Match 281 release captures across the three listening-test modes,
        rate setup orders and timed edits. Reopen edited Init slots in REAPER.
  - [x] Capture both original editors and verify the published
        six live snapshots independently of the four host programs.
  - [ ] Finish matching editor state and renderer permissions in Phase
        7.8. Verify native hosts and same-value audio-only queue writes.
- [ ] [Tiny-Q](../vst3go-plugins/plugins/eq/tiny-q/README.md)
  - [x] Compare 363 renders across the website release and two matching
        developer checkout builds. Restore the four editable Init slots.
  - [ ] Verify the native editor, its snapshots and other native hosts.
- [ ] [UNIQUE EQ](../vst3go-plugins/plugins/eq/unique-eq/README.md)
  - [x] Match 180 renders from both releases, including fractional Power
        and Pad behavior. Reopen all seven controls and the editable Init slot.
  - [x] Capture the published 2008 and retained Win64 editors. Verify
        native Pad attenuation at normalized zero and distinct dial input.
  - [ ] Resolve native signed Pad, original project recall, the 2010
        editor fault and additional native hosts.
- [ ] [Valuable EQ](../vst3go-plugins/plugins/eq/valuable-eq/README.md)
  - [x] Compare Valueable and Valueable Stereo against five released
        DLLs. Match all 772 renders on the channels written by the originals.
  - [x] Verify explicit Mono selection and fresh REAPER reopen for both classes.
  - [x] Capture both editor layouts across all five releases. Verify
        the linked editor's same-value write to explicit Mono and the
        exact eight external response-table mappings per DLL.
  - [ ] Finish Phase 7.8 artwork and editor parity and verify
        remaining hosts within the author's noncommercial terms.

#### Filters and crossovers

- [ ] [Bugpass](../vst3go-plugins/plugins/filter/bugpass/README.md)
  - [x] Compare 54 original renders and verify 3072-sample compensation
        at 48 and 96 kHz. Reopen editable programs in REAPER.
  - [x] Capture and match all 13 paired states of the published
        full editors. Verify independent, coupled and crossed cutoffs.
  - [ ] Complete the matching editor after artwork permission and
        manual/factory endpoint identity. Verify soft bypass and
        additional native hosts.
- [ ] [Bugpass Lite](../vst3go-plugins/plugins/filter/bugpass-lite/README.md)
  - [x] Compare both released binaries across 108 renders. Verify editable
        programs and the modern 768-sample compensation in REAPER.
  - [ ] Verify original editor and additional native hosts. The older ZIP
        advertises 1024 samples for the same measured 768-sample delay.
- [ ] [Butterworth Filters](../vst3go-plugins/plugins/filter/butterworth-filters/README.md)
  - [ ] High-pass mono and stereo
  - [ ] Low-pass mono and stereo
  - [ ] Frequency splitter
  - [ ] Butterworth²HP oversampled edition
  - [x] Compare 509 release renders across nine VST3 classes. Verify mono
        and stereo routing, split summation, oversampling and saved sessions
        on Linux.
  - [ ] Finish editor parity in Phase 7.8, float64 processing and exact
        live oversampler selector transitions.
- [ ] [Chebyshev Filters](../vst3go-plugins/plugins/filter/chebyshev-filters/README.md)
  - [ ] Type I high-pass and low-pass, including mono editions
    - [x] Match the modern stereo HP and LP, the HP mono wrapper and the
          2008 HP. Verify response, automation and saved Linux sessions.
    - [x] Match 78 retained Type I LP mono source captures. Reopen and
          render the mono source class at two rates in REAPER.
    - [ ] Resolve the 2008 LP release's nonfinite order-three response.
  - [ ] Type II high-pass
    - [x] Compare both published HP editions and frequency correction.
          Reopen and render the two editions in REAPER.
    - [ ] Verify original editor and additional native hosts.
  - [ ] Type II low-pass
    - [x] Match 96 unchanged Pascal source renders. Reopen and render the
          stereo source class with frequency correction in REAPER.
    - [ ] Verify the exact retained x64 build on a supported Windows host.
          The website archive contains only the license and Wine reports
          error 998 during binary initialization.
- [ ] [Dual Linkwitz-Riley Filters](../vst3go-plugins/plugins/filter/dual-linkwitz-riley-filters/README.md)
  - [x] Compare 78 release renders across the four modes and timed changes.
        Verify both editable slots and reopen bandpass output in REAPER.
  - [ ] Verify the original editor and remaining native hosts.
- [ ] [Hum Removal](../vst3go-plugins/plugins/filter/hum-removal/README.md)
  - [x] Match 187 audible release traces, including fixed-rate capture,
        filter transitions and harmonic attenuation. Reopen the edited
        programs and capture profile in Linux REAPER.
  - [ ] Verify the native editor and remaining hosts. The archived x64
        callback leaves output buffers untouched.
- [ ] [Lavaland](../vst3go-plugins/plugins/filter/lavaland/README.md)
  - [x] Match 78 release renders across the five oversampling settings,
        live edits and rail saturation. Reopen both tested settings in REAPER.
  - [x] Compare both 302 × 195 original editors in all 17 captured states
        and verify their matching circular dial and reopen behavior.
  - [ ] Resolve the original artwork permission in Phase 7.8. Verify
        repeated same-value setter behavior and remaining native hosts.
- [ ] [Linear Phase Butterworth](../vst3go-plugins/plugins/filter/linear-phase-butterworth/README.md)
  - [x] Match HP and LP audio and adaptive latency across 252 release renders.
        Verify manual edits and restore compensation in fresh REAPER renders.
  - [x] Port the published HP and LP Windows and X11 editors. Match all
        32 original captures and verify both edits in native Linux REAPER.
  - [ ] Locate the original Pascal entry point. Verify audio-queue latency
        transitions, live FIR history and native hosts.
- [ ] [Linear Phase Frequency Crossover](../vst3go-plugins/plugins/filter/linear-phase-frequency-crossover/README.md)
  - [x] Match 432 release renders, including timed cutoff edits. Reopen the
        mono input and two output routes with 1024-sample PDC at 48 and 96 kHz.
  - [ ] Verify the native editor and additional hosts. The 2009 release
        reports zero latency for essentially the same response.
- [ ] [MoogVST](../vst3go-plugins/plugins/filter/moogvst/README.md)
  - [x] Match 120 normal release renders and the six high-resonance cases
        with explicit controls. Reopen Init and driven settings in REAPER.
  - [x] Port the released 297 × 79 Windows scrollbar view and match all 11
        compared states. The retained `NoEf` produced no child window.
  - [x] Verify pointer edits and project recall with the X11 editor in
        native Linux REAPER.
  - [ ] Finish editor parity in Phase 7.8 and verify the retained DSP
        and other hosts. The VST3 uses the displayed zero resonance at startup.
- [ ] [Phase Rotator](../vst3go-plugins/plugins/filter/phase-rotator/README.md)
  - [x] Match 240 audible captures and verify unity magnitude, group delay
        and six timed controls. Reopen the edited stereo setting in REAPER.
  - [x] Match 12 additional captures of MIDI CC70–72 across channels and
        verify the same controls in a reopened REAPER MIDI session.
  - [ ] Verify the original editor and other native hosts.
        The published headless x64 replacing callback leaves buffers unchanged.
- [ ] [QR-Filter](../vst3go-plugins/plugins/filter/qr-filter/README.md)
  - [x] Match 117 released stereo renders, including running Q and R edits.
        Reopen independent damping and latched spacing in Linux REAPER.
  - [ ] Finish editor parity in Phase 7.8 and verify additional native hosts.
- [ ] [Rubberfilter](../vst3go-plugins/plugins/filter/rubberfilter/README.md)
  - [x] Match 222 renders across the 2007 and 2010 releases. Verify order 64,
        the edition-specific Power behavior and edited programs in REAPER.
  - [ ] Verify the original editor, remaining automation paths and additional
        native hosts.
- [ ] [Simple Linear Phase Filter](../vst3go-plugins/plugins/filter/simple-linear-phase-filter/README.md)
  - [x] Linear Phase LP
    - [x] Compare all 22 windows, saved state, tail and compensation on Linux.
  - [x] Linear Phase HP
    - [x] Compare both released HP binaries, all windows, state and compensation on Linux.
  - [x] Match 138 LinearPhaseFilterFFT split captures outside the original
        uninitialized High startup. Verify live and reopened compensation
        for the measured delay, which differs from the original 1024 report.
  - [ ] Verify the HP and LP editors, time-varying automation and VST2
        preset import. Verify native Windows and macOS hosts for all classes.
- [ ] [Simple Linear Phase Linkwitz-Riley Filter](../vst3go-plugins/plugins/filter/simple-linear-phase-linkwitz-riley-filter/README.md)
  - [x] Match the HP and LP filter audio and reported latency across 846
        captures. Reopen eight compensated REAPER projects at 48 and 96 kHz.
  - [ ] Verify live convolution history, audio-queue latency automation, the
        original editors and additional native hosts.
- [ ] [Simple Linkwitz-Riley Crossover](../vst3go-plugins/plugins/filter/simple-linkwitz-riley-crossover/README.md)
  - [x] Match the x86 LinkwitzRiley and LinkwitzRileyStereo across 162 renders.
        Verify unity summation and reopen their two- and four-channel routes.
  - [ ] Validate additional native hosts and recover an intact original
        macOS binary. The archived x64 replacing and accumulating paths
        leave the output buffers untouched.
- [ ] [SimpleFilter](../vst3go-plugins/plugins/filter/simplefilter/README.md)
  - [x] Port the audible Win32 checkout edition and match 162 float32
        captures. Reopen its edited and untouched presets in REAPER.
  - [ ] Verify other hosts and recover an audible reference for the published
        x64 edition. Both checked x64 builds left output buffers untouched.
- [ ] [Weighting Filter](../vst3go-plugins/plugins/filter/weighting-filter/README.md)
  - [x] Match 176 mono renders bit for bit across both distinct releases.
        Verify the original host controls and reopen edited banks in REAPER.
  - [ ] Verify additional host platforms.

### 7.2 Dynamics, bass and distortion

- [x] Port the reproducible dynamics processors, waveshapers and bass
      effects. Measure static curves, attack/release, lookahead, sidechain
      routing, harmonics, aliasing, saturation and oversampling.
- [ ] Close the remaining per-product reference, editor, rights and native
      host checks below.

#### Bass

- [ ] [Bass Baron](../vst3go-plugins/plugins/bass/bass-baron/testdata/reference/CAPTURE.md)
  - [x] Match 132 captures from the published x64 release, covering float32,
        float64, live algorithm and response changes, lowcut and program recall.
        Reopen independently edited programs in REAPER. The port uses the
        pinned DAV soft-knee gain from [algo-dsp PR #48](https://github.com/CWBudde/algo-dsp/pull/48).
  - [ ] Resolve the published x86 callback fault, finish editor parity in
        Phase 7.8 and verify other host platforms.
- [ ] [Bass Extender](../vst3go-plugins/plugins/bass/bass-extender/README.md)
  - [x] Match the divider, crossover, detector and sample-offset edits against
        360 audible x86 captures. Validate and reopen four REAPER projects,
        including mid-only routing and independently edited program slots.
  - [ ] Verify the x64 callback, which left outputs untouched under Wine.
        Finish editor parity in Phase 7.8 and verify additional hosts.
        Reconcile the original zero tail with the measured shaped output.
- [ ] [SubBoost](../vst3go-plugins/plugins/bass/subboost/README.md)
  - [x] Match 102 published Win32 renders and compare 102 retained Win32
        renders. Verify sample-offset edits, effective Tune and Order zero
        state and four reopened REAPER projects.
  - [ ] Finish editor parity in Phase 7.8 and verify retained Win64 audio
        and additional hosts. The VST3 keeps the dry mix at legacy Key Osc overflow.

#### Dynamics

- [ ] [Adhesive](../vst3go-plugins/plugins/dynamics/adhesive/README.md)
  - [x] Match 108 release captures for compression, mix, clip, bypass and
        the mono sidechain. Reopen six REAPER sessions with edited slots,
        routed and disconnected auxiliary inputs.
  - [x] Capture both released 382 × 322 editors and verify their
        controls, sidechain switch and live gain-reduction meter.
  - [ ] Finish Phase 7.8 and verify original sidechain edit timing and native
        hosts. The port selects the sidechain immediately and the retained
        x64 DLL failed to load under Wine.
- [ ] [Audiocation Compressor](../vst3go-plugins/plugins/dynamics/audiocation-compressor/testdata/reference/CAPTURE.md)
  - [x] Port the released DVL1 mono and DVL2 stereo classes. Match 196
        transformer, detector, automation, finite expansion and rate-change
        captures. Reopen both layouts and edited programs in REAPER.
        Use the pinned DAV curve and timing from [algo-dsp PR #49](https://github.com/CWBudde/algo-dsp/pull/49).
  - [x] Compare the six original 860 × 186 editors, including the released
        mono/stereo control parity, live gain reduction and reopened state.
  - [ ] Finish Phase 7.8, verify retained editions and native hosts. The
        port underflows safely at extreme expansion.
- [ ] [EnhancedGate](../vst3go-plugins/plugins/dynamics/enhancedgate/README.md)
  - [x] Match all 114 x86 release captures bit for bit, including the +40 dB
        startup gain, explicit +1 dB endpoint write and Power bypass. Reopen
        and render six REAPER sessions with the endpoint state preserved.
  - [x] Verify the retained Win64 DLL and both VST3 classes against all 114
        audio cases with the editor closed.
  - [ ] Finish Phase 7.8 editor parity and verify additional native hosts.
        The archived wrapper leaves the gate detector silent.
- [ ] [Hard Knee Compressor](../vst3go-plugins/plugins/dynamics/hard-knee-compressor/README.md)
  - [x] Match 72 x86 release captures, including independent stereo channels,
        startup control values and the 0.01 ms attack. Verify sample-offset
        edits and four reopened REAPER projects.
  - [x] Verify the retained Win64 audio with the editor closed. Its 72
        stereo captures match the published Win32 captures bit for bit.
  - [ ] Finish Phase 7.8 editor parity and verify additional native DAWs.
- [ ] [LA4029](../vst3go-plugins/plugins/dynamics/la4029/README.md)
  - [x] Port the 2008 and 2010 releases separately. Compare both sample
        widths in 192 captures, including the linked detector, wet mix and
        live highpass changes. Reopen and render four REAPER projects.
        Use the two measured gain curves from [algo-dsp PR #50](https://github.com/CWBudde/algo-dsp/pull/50).
  - [ ] Finish Phase 7.8 editor parity and verify native hosts. The two
        released forms and their original meters have been captured.
- [ ] [Lightweight Dynamics](../vst3go-plugins/plugins/dynamics/lightweight-dynamics/testdata/reference/CAPTURE.md)
  - [x] Match 48 x86 release renders through the gate, compressor, limiter
        and Soft Clip paths, including the original right-only Soft Clip
        detector and Auto MakeUp latch. Reopen edited programs in REAPER.
  - [x] Verify the published HWND editor, static characteristic plot and
        saved-project recall in Windows REAPER under Wine. The gate meters
        and their labels are hidden in the published original.
  - [ ] Finish Phase 7.8 editor parity and verify native hosts. The published
        VST2 double callback left its output buffers untouched.
- [ ] [Lightweight Feedback Compressor](../vst3go-plugins/plugins/dynamics/lightweight-feedback-compressor/README.md)
  - [x] Match 156 finite comparisons per class for the 2010 archive/installer,
        September 2009 Series and March 2009 ZIP releases. Verify the different
        clipping and adaptive feedback paths and reopen 12 REAPER projects.
  - [ ] Finish editor parity in Phase 7.8 and verify additional native
        hosts. The ports keep audio finite at the measured legacy ratio
        and makeup overflows.
- [ ] [Lightweight Feedback Limiter](../vst3go-plugins/plugins/dynamics/lightweight-feedback-limiter/README.md)
  - [x] Match 252 x86 captures from both distributions, including minimum
        timing, auto-makeup, channel routing and timed edits. Reopen five
        REAPER projects with all editable slots and the pinned feedback
        timing from [algo-dsp PR #51](https://github.com/CWBudde/algo-dsp/pull/51).
  - [ ] Finish editor parity in Phase 7.8 and verify additional native hosts.
- [ ] [Lightweight Multiband Compressor](../vst3go-plugins/plugins/dynamics/lightweight-multiband-compressor/README.md)
  - [x] Port the archive/installer, Series and ZIP variants. Match 288 finite
        captures and verify finite output in 24 zero-ratio runs. Reopen six
        REAPER projects with independently edited splits and band controls.
  - [x] Port the three HWND forms and verify the four transfer plots and
        Auto Gain behavior against all four published distributions.
  - [ ] Finish Phase 7.8 editor parity and verify additional native hosts.
- [ ] [Lightweight Soft Knee Compressor](../vst3go-plugins/plugins/dynamics/lightweight-soft-knee-compressor/testdata/reference/CAPTURE.md)
  - [x] Port three release editions and match 159 captures across the
        detector timings, clip curves, stereo routing and editable programs.
        Verify independent edits in a reopened REAPER project.
  - [ ] Finish editor parity in Phase 7.8 and verify additional native hosts.
        The published VST2 double callback left outputs untouched.
- [ ] [Lightweight Soft Knee Gate](../vst3go-plugins/plugins/dynamics/lightweight-soft-knee-gate/README.md)
  - [x] Verify 132 cases per release class, including the different timing
        curves, sample-offset edits and factory knees above 10 dB. Reopen
        and render 12 REAPER sessions with edited and untouched slots.
  - [ ] Finish editor parity in Phase 7.8 and verify additional hosts. The
        port evaluates finite underflow where the released x87 exponent wraps.
- [ ] [Lightweight Soft Knee Limiter](../vst3go-plugins/plugins/dynamics/lightweight-soft-knee-limiter/README.md)
  - [x] Match 576 renders from four distributions, retaining the 2010 and
        2009 clipping curves in two classes. Verify sample-offset edits,
        eleven editable slots and five reopened REAPER projects.
  - [ ] Finish editor parity in Phase 7.8 and verify the retained Win64
        behavior and additional hosts.
- [ ] [Lightweight Upward Compressor](../vst3go-plugins/plugins/dynamics/lightweight-upward-compressor/README.md)
  - [x] Match 252 captures from the archive and Series releases. Verify both
        clip curves, upward gain, latched makeup, all programs and four
        reopened REAPER projects using the curve from [algo-dsp PR #52](https://github.com/CWBudde/algo-dsp/pull/52).
  - [ ] Finish editor parity in Phase 7.8 and verify other host platforms.
        The port bounds gain and output at exponent overflow.
- [ ] [Limiter](../vst3go-plugins/plugins/dynamics/limiter/testdata/reference/CAPTURE.md)
  - [x] Match all 72 renders from the three audible retained binaries sample
        for sample. Reopen the unassigned timing and explicit minimum timing
        states and the edited Default program in REAPER.
  - [ ] Verify an audible published x64 callback in another host and test
        additional native VST3 hosts. The released x64 callbacks left the
        float32 and float64 output buffers untouched under Wine.
- [ ] [Lookahead Limiter](../vst3go-plugins/plugins/dynamics/lookahead-limiter/README.md)
  - [x] Match the measured audio and program values and verify saved delay
        and compensation in REAPER on Linux.
  - [ ] Finish editor parity in Phase 7.8 and verify live delay changes
        and other host platforms.
- [ ] [Multiband Compressor](../vst3go-plugins/plugins/dynamics/multiband-compressor/README.md)
  - [x] Match 132 original x86 captures for the linked three-band paths,
        startup aliases, crossover and dynamics edits. Reopen six REAPER
        projects, including the untouched and edited high crossover settings.
  - [x] Capture the 775 × 307 original editor and verify both crossover
        scrollbars, the 15 band dials and 13 live meters.
  - [ ] Finish Phase 7.8 and verify the retained Win64 callback and
        additional hosts. The retained x64 DLL failed to load under Wine.
- [ ] [Sidechain Compressor](../vst3go-plugins/plugins/dynamics/sidechain-compressor/README.md)
  - [x] Compare all 13 released programs and the loaded detector path.
        Validate the Linux class and restore the nested state in REAPER.
  - [ ] Finish detector and editor parity in Phase 7.8 and verify native hosts.
- [ ] [Simple Compressor](../vst3go-plugins/plugins/dynamics/simple-compressor/README.md)
  - [x] Match 72 stable January 2010 Win32 renders, including the measured
        RMS window, queued edits and four reopened REAPER projects.
  - [ ] Finish editor parity in Phase 7.8 and confirm the 2008 ZIP and
        published x64 audio in other native hosts. The ZIP
        returned nonfinite samples, and the published x64 build returned
        silence. The VST3 resumes finite compression after silence.
- [ ] [Simple Feedback Compressor](../vst3go-plugins/plugins/dynamics/simple-feedback-compressor/README.md)
  - [x] Compare the audible 2010 edition across three sample rates and two
        block sizes. Verify zero latency, tail and saved settings on Linux.
  - [ ] Verify the custom editor and remaining host platforms.
- [ ] [Simple Gate](../vst3go-plugins/plugins/dynamics/simple-gate/README.md)
  - [x] Port both audible releases. Compare 270 bit-exact renders against
        five original binaries at 44.1, 48 and 96 kHz, including live changes
        and the ZIP's displayed 0 dB and effective −40 dB startup threshold.
        Verify explicit same-value edits and six independently reopened REAPER
        projects, SDK validation for both classes and Windows x64 cross-build.
  - [ ] Verify the 54 untouched-buffer renders from the published headless
        x64 binary in another host, and compare the original editor and
        physical Windows and macOS host behavior.
- [ ] [Simple Limiter](../vst3go-plugins/plugins/dynamics/simple-limiter/testdata/reference/CAPTURE.md)
  - [x] Compare the published four-control and retained three-control
        editions. Match 60 published renders within 1.20e−7 and all 24 retained
        renders exactly. Verify all 72 plain Limiter regression renders,
        SDK validation and REAPER save and reopen for both classes.
  - [ ] Finish Phase 7.8 editor parity and verify the remaining native host
        platforms.
- [ ] [Smooth Multiband Compressor](../vst3go-plugins/plugins/dynamics/smooth-multiband-compressor/README.md)
  - [x] Match 114 Win32 captures within 5.97e−7, including queued crossover
        edits, the Smooth mode from [algo-dsp PR #53](https://github.com/CWBudde/algo-dsp/pull/53),
        Limit and the original frame-16 impulse peak with zero reported latency.
        Validate the class and reopen four REAPER projects within 1.20e−7.
  - [x] Capture the 800 × 402 original editor and verify linking, switches,
        bypass, unchanged plots during processing and pixel-exact reopening.
  - [ ] Finish Phase 7.8 and verify Windows and macOS hosts.
- [ ] [Soft Knee Feedback Compressor](../vst3go-plugins/plugins/dynamics/soft-knee-feedback-compressor/testdata/reference/CAPTURE.md)
  - [x] Port both releases and compare 180 original captures. The 2010 class
        matches within 4.77e−7. The 2008 ZIP matches 74 renders within 1.20e−7.
        Its 16 high-feedback traces differ by up to 0.02771 peak and 1.31%
        relative RMS. Verify eight reopened REAPER renders within 2.39e−7,
        both classes in the SDK Validator, and a Windows x64 cross-build.
  - [x] Match both published HWND editors and recall their independent
        dial edits in Windows REAPER under Wine.
  - [ ] Finish Phase 7.8 editor parity and verify additional native hosts.
        The ZIP uses the fixed-rate feedback circuit and its displayed zero
        values only replace the effective settings when explicitly edited.
- [ ] [Soft Knee Feedback Limiter](../vst3go-plugins/plugins/dynamics/soft-knee-feedback-limiter/testdata/reference/CAPTURE.md)
  - [x] Compare the audible September 2008 ZIP and January 2010 SKLDM
        builds. Match 228 renders within 4.77e−7 on finite samples and
        eight reopened REAPER projects within 2.99e−8. Map the ZIP's
        cold zero-input NaNs to silence. Validate both classes and cross-build
        them for Windows x64.
  - [ ] Locate an audible binary or executable DSP for the separately
        named SKFBLimiter prototype. The retained implementation is disabled.
  - [x] Match all 34 original captures on Windows and X11, including captions.
        Verify both classes and independent saved-project recall in Windows
        REAPER under Wine and native Linux REAPER.
  - [ ] Check the retained x64 binary, which fails to load with Wine error
        998, and verify the remaining platforms and native hosts.
- [ ] [Transient Bug](../vst3go-plugins/plugins/dynamics/transient-bug/testdata/reference/CAPTURE.md)
  - [x] Match every finite sample across 96 BugWars renders. Use the finite
        zero-Attack limit where the original emits NaNs.
  - [x] Match 240 TrBug renders within 1.61e−22, including all selector modes,
        both styles, the noise gate and the editable `init` program.
  - [x] Verify 24 queued-automation renders and save and reopen both classes
        in REAPER. Validate both classes in the SDK Validator.
  - [ ] Compare the original BugWars editor and verify remaining native hosts.

#### Distortion

- [ ] [2-Band Distortion](../vst3go-plugins/plugins/distortion/2-band-distortion/testdata/reference/CAPTURE.md)
  - [x] Compare 522 original captures across both modern builds and the 2008
        ZIP. Match modern renders within 5.97e−8 and the ZIP within 3.52e−6.
        Verify 18 reopened REAPER sessions, including edited program slots and
        the ZIP's factory silence versus explicit zero drive. Validate all
        three classes and cross-build them for Windows x64.
  - [x] Verify the Windows editor against all seven custom originals and
        verify all three classes in REAPER under Wine. The editor probe
        loads all 12 originals, including the four x64 GUI artifacts.
  - [ ] Verify native Windows and macOS hosts. Resolve the standalone x64
        output and the four other x64 load faults in the audio probe.
- [ ] [Advanced Clipper](../vst3go-plugins/plugins/distortion/advanced-clipper/README.md)
  - [x] Match 432 audible captures from both Win32 releases within 5.97e−8.
        Verify sample-offset automation and the 2008 fixed-rate filter
        behavior using the float64 path from [algo-dsp PR #54](https://github.com/CWBudde/algo-dsp/pull/54).
        Validate both VST3 classes and match five reopened REAPER projects
        within 1.33e−19.
  - [x] Port both audible original Windows editors, verify the licensed
        dials, and compare 42 captures with the modern live metering active.
  - [ ] Verify x64 audibility in an independent Windows host and the
        original float64 callback. The 144 x64 Wine captures were silent.
        Finish editor parity and native VST3 host checks.
- [ ] [Amp Sim](../vst3go-plugins/plugins/distortion/amp-sim/testdata/reference/CAPTURE.md)
  - [x] Compare 378 renders from the audible Win32 archive and both installer
        builds. Verify all seven cabinets, stereo and summed routing, both
        presets, live controls and noise RMS within 1.05%. Confirm the cold
        44.1 kHz D.I. behavior and the trim changes tied to parameter writes.
  - [x] Reopen four REAPER projects with both editable slots. Compare D.I.
        from frame zero and Mesa-Boogie after the 2048-frame bias settling
        window. Validate the class and cross-build it for Windows x64.
  - [x] Port the October 2011 HWND form and verify 88 captures and edit
        traces against four GUI originals. Classify all nine binaries.
  - [ ] Finish February 2010 edition mapping, editor parity in Phase 7.8,
        and physical Windows and macOS host checks.
        Check the headless x64 archive in another host. Its float32 and
        float64 callbacks left the output untouched in Wine.
- [ ] [Analogue Mojo](../vst3go-plugins/plugins/distortion/analogue-mojo/testdata/reference/CAPTURE.md)
  - [x] Compare 660 finite renders across five verified profiles, including
        120 fresh-process retained x86 renders. Verify sample error within
        9.54e−7 and harmonic amplitude error within 2.56e−8, SDK validation
        and all five class states after reopening a REAPER project.
  - [ ] Verify retained x86 repeat-instance gain, the January x64 no-write
        callback, the older x86 build's nonfinite output and the i386 Mac
        build. Compare original editors and native hosts.
- [ ] [Chebyshev Waveshaper](../vst3go-plugins/plugins/distortion/chebyshev-waveshaper/testdata/reference/CAPTURE.md)
  - [x] Port the 2010 and 2008 editions with 24 signed harmonics and an
        unclamped evaluator from [algo-dsp PR #55](https://github.com/CWBudde/algo-dsp/pull/55).
        Compare 732 original renders and eight reopened REAPER projects.
        Validate both classes and cross-build them for Windows x64.
  - [x] Verify 366 audio traces per retained editor class. The
        freestanding host opens the retained Win64 originals and verifies
        byte-for-byte output. Add retained Win32 and Win64 class IDs.
  - [ ] Resolve the headless initialization faults and the 2011 custom
        Win64 release with untouched audio buffers. Finish Phase 7.8 editor
        parity and verify native Windows and macOS hosts.
- [ ] [Christortion](../vst3go-plugins/plugins/distortion/christortion/testdata/reference/CAPTURE.md)
  - [x] Compare 1,320 captures from four published releases and the retained
        Win64 build. Verify all sixteen editable slots, both 2006 oversampling
        paths, signed phase interpolation, DC and the retained 2 dB Carnaval
        alias. Peak finite sample error stays within 2.39e−7.
  - [x] Reopen and render ten REAPER projects within 1.82e−12. Verify each
        edited inactive slot, validate all five classes and cross-build for
        Windows x64.
  - [x] Capture 62 states across five original editors. Verify the
        distinct harmonic, phase, DC and plot controls.
  - [ ] Confirm the background artwork permission and verify exact
        modifier behavior and physical Windows and macOS hosts.
        The native VST3 runtime still exposes only float32 processing.
- [ ] [Decimator](../vst3go-plugins/plugins/distortion/decimator/README.md)
  - [x] Match all 120 comparable original renders bit for bit, including the
        fractional hold phase, right-channel high-pass coupling, three
        editable programs and six MIDI CC mappings at their queued sample offsets.
        Validate the VST3 and reopen three repeatable REAPER projects.
  - [ ] Finish editor parity in Phase 7.8, verify native Windows and macOS
        hosts, and support the measured original float64 input path. REAPER's
        variable silent pre-roll affects hold phase.
- [ ] [Dynamite](../vst3go-plugins/plugins/distortion/dynamite/PORT.md)
  - [x] Compare 108 archived Win32 renders for the four-step, 12-tap stereo
        classic profile within 1.20e−7. Verify synthetic profile import,
        both edited program slots after REAPER reopen and SDK validation.
  - [x] Verify the 2006 archive and identical retained alpha installer
        use a 459 × 202 live editor. Measure 13 taps and five steps after
        editor reopen and the independent saved 12-tap/four-step profile.
  - [ ] Resolve the loose Win32 build's Gain, audio and editor faults.
        Extend live geometry and profile behavior for the matching editor
        in Phase 7.8. The publisher installers remain encrypted.
- [ ] [Exciter](../vst3go-plugins/plugins/distortion/exciter/testdata/reference/CAPTURE.md)
  - [x] Match 342 renders across the 2008, 2010 and 2011 editions. Verify
        the 2011 reset on resume and the older editions' retained history,
        both editable slots, and twelve reopened REAPER projects within
        5.39e−7. Recheck all 522 2-Band Distortion traces after sharing the
        legacy filter. Validate all classes and cross-build for Windows x64.
  - [x] Capture eleven original editors and port three HWND views.
        Compare 150 pairs and verify the modern and legacy dial input.
  - [ ] Verify the retained Win32 pre-metadata failure and the x64 no-write
        or load failures in another host. Finish editor parity in Phase 7.8
        and verify physical Windows and macOS hosts.
- [ ] [Hysteresis](../vst3go-plugins/plugins/distortion/hysteresis/testdata/reference/CAPTURE.md)
  - [x] Match 468 renders across all six Win32 and Win64 originals bit for
        bit with the Preisach processor from [algo-dsp PR #56](https://github.com/CWBudde/algo-dsp/pull/56).
        Verify independent loops, saturation, nearest-even thresholds,
        rate and activation transitions and updates at the displayed 0 dB.
  - [x] Verify the host parameter view, all six reopened REAPER renders,
        SDK validation, and the Windows x64 cross-build.
  - [ ] Verify physical Windows and macOS VST3 hosts.
- [ ] [OpAmp](../vst3go-plugins/plugins/distortion/opamp/README.md)
  - [x] Match all 96 Win32 Digital OpAmp Simulation traces bit for bit using
        the saturation function from [algo-dsp PR #57](https://github.com/CWBudde/algo-dsp/pull/57).
        Verify queued gain changes and both edited slots through the VST3 ABI,
        four reopened REAPER renders, and SDK validation.
  - [x] Capture the 269 × 120 original editor and measure its gauge gestures,
        external automation and editor reopening.
  - [ ] Finish Phase 7.8 editor parity and verify physical Windows and macOS hosts.
- [ ] [Oversampled Tanh](../vst3go-plugins/plugins/distortion/oversampled-tanh/PORT.md)
  - [x] Compare 540 Win32 and Win64 traces across the published and retained
        classes. Verify 16 and zero samples of latency, transition resets on
        same-value writes and saved overrides in REAPER, and SDK validation.
        Use the allocation-free coefficient updates from
        [algo-dsp PR #58](https://github.com/CWBudde/algo-dsp/pull/58).
  - [ ] Verify the native editor, redistribution permissions, and physical
        Windows and macOS hosts.
- [ ] [Scary](../vst3go-plugins/plugins/distortion/scary/PORT.md)
  - [x] Match all 288 captures across the 2005 website, retained Betabugs
        and retained Waveshaper classes. Verify cold settings, same-value
        writes, live changes, rate handling and all four editable slots.
  - [x] Verify nine reopened REAPER renders, SDK validation and the
        Windows x64 cross-build.
  - [x] Compare 54 editor frames across three Win32 originals and
        verify distinct appearance and reopen behavior.
  - [ ] Verify artwork reuse permission and finish editor parity and
        physical Windows and macOS VST3 checks.
- [ ] [TanhWaveshaper](../vst3go-plugins/plugins/distortion/tanhwaveshaper/testdata/reference/CAPTURE.md)
  - [x] Compare 396 captures per class for the audible 2009 stereo, retained
        stereo and Plugin Match mono editions. Verify curve selection,
        oversampling, alias rejection, and twelve reopened REAPER projects.
        Validate all three classes and cross-build the Windows x64 bundle.
  - [ ] Verify the x64 stereo no-write and load failures, the Plugin Match
        x86 first-block fault, and physical Windows and macOS VST3 hosts.
- [ ] [Toadstunnel](../vst3go-plugins/plugins/distortion/toadstunnel/README.md)
  - [x] Port the 2003 Toadstunnel class. Match 48 undithered renders exactly
        and compare high-pass dither energy and timing in 24 cases. Verify
        four editable slots, queued changes, SDK and four REAPER reopens.
  - [x] Port Toadstunnel². Verify all eleven routing modes, crossover,
        oversampling, and 544 finite comparisons. Match three queued
        automation renders and reopen four REAPER projects. Use valid
        child depths where six original presets produced nonfinite audio.
  - [ ] Confirm the six nonfinite factory recalls in a native Win32 host.
  - [x] Open both original editors and compare initial appearance, host
        automation and editor reopening in the standalone Wine probe.
  - [ ] Finish editor parity in Phase 7.8 and verify Windows and macOS hosts.
        Compare the 2003 dithered-block integer sentinel on native Win32.
- [ ] [Tubster](../vst3go-plugins/plugins/distortion/tubster/PORT.md)
  - [x] Verify the original editor-open capture path and the eight harmonic
        controls. Match 300 original float32 renders within 3.82e−6 and
        preserve the active-harmonic mask across REAPER reopen. Validate
        the VST3 class and the original's working double callback.
  - [x] Capture the original editor and verify its out-of-range gauge
        edits and the two live resampling adjustments.
  - [ ] Identify the original Pascal entry point. Verify VST3 double audio
        and physical Windows and macOS VST3 hosts. Complete the rights and
        live DSP work for the editor in Phase 7.8.

### 7.3 Modulation, delay, pitch, spectral processing and reverb

- [x] Compare modulation speed/depth and channel phase, delay taps and
      feedback, pitch ratio and transients, noise profiles, impulse responses
      and reverb decay across the reproduced editions. Use envelope or spectral
      comparisons for random processes. Keep outstanding edition, transition,
      asset and native host checks with their products.

#### Modulation

- [ ] [Barberpole Flanger](../vst3go-plugins/plugins/modulation/barberpole-flanger/testdata/reference/CAPTURE.md)
  - [x] Match 126 renders bit for bit across all four audible Win32 binaries.
        Verify modulation modes, stereo offsets, editable programs, six
        reopened REAPER renders, SDK validation, and a Windows x64 cross-build.
  - [x] Port the published 247 × 115 Win32 form to HWND with the licensed
        original dial atlas. Match 20 captures and verify Windows REAPER
        project recall under Wine.
  - [ ] Verify the Win64 original's audio on native Windows, compare the
        retained editor variants, and finish platform parity in Phase 7.8.
- [ ] [Flanger](../vst3go-plugins/plugins/modulation/flanger/PORT.md)
  - [x] Compare 774 renders across the 2010, later editor and headless
        classes. Verify the fixed oscillator clock, variable delay, Mix
        behavior, and edition-specific activation using
        [algo-dsp PR #59](https://github.com/CWBudde/algo-dsp/pull/59).
  - [x] Verify nine phase-aligned reopened REAPER renders, SDK validation,
        and the Windows x64 cross-build.
  - [ ] Verify the original editor and artwork permissions, early
        headless x64 no-write builds, the i386 Mac release, VST3 double
        audio, and physical Windows and macOS hosts.
- [ ] [ITA Phaser](../vst3go-plugins/plugins/modulation/ita-phaser/testdata/reference/CAPTURE.md)
  - [x] Match all 126 published Win32 renders exactly. Verify the notch
        sweep, stereo traces, startup Mix history, six reopened REAPER
        renders, SDK validation and the Windows x64 cross-build.
  - [x] Port the 377 × 217 June 2005 HWND editor. Match all 18
        published panels and the original dual UI and host mappings.
  - [x] Port the X11 editor and verify physical Rate editing and
        project recall in native Linux REAPER.
  - [ ] Locate the published ITAP Pascal entry point. Finish Phase 7.8
        platform parity and verify physical Windows and macOS hosts.
- [ ] [Phase-O-Matic](../vst3go-plugins/plugins/modulation/phase-o-matic/PORT.md)
  - [x] Match 1,248 original captures bit for bit across the website
        editor, later editor and retained headless classes. Verify rate
        assignment order, sample-offset edits, and saved Default state in
        REAPER. Validate all three classes.
  - [ ] Resolve the early 2008 control range and published x64 no-write
        outcomes. Verify VST3 double audio, native editors and hosts.
- [ ] [Ring Modulator](../vst3go-plugins/plugins/modulation/ring-modulator/README.md)
  - [x] Mono edition audio and state.
  - [x] Stereo edition audio and state.
  - [x] Quad edition audio and state.
  - [x] Compare all three VST3 classes to the audible x86 releases.
        Verify quad routing, program state and independent controls in REAPER.
  - [ ] Verify the native editors, the x64 release discrepancy and other hosts.
- [ ] [Simple Chorus](../vst3go-plugins/plugins/modulation/simple-chorus/testdata/reference/CAPTURE.md)
  - [x] Compare 114 scenarios per class across the 2009, later editor
        and retained host-editor builds. Verify settled dry taps, stereo
        drift statistics, and repeated renders from the saved seed in
        twelve reopened REAPER projects. Validate and cross-build.
  - [ ] Resolve the x64 no-write and load outcomes and the retained Win32
        callback fault. Finish editor parity in Phase 7.8, VST3 double audio and
        physical Windows and macOS hosts.
- [ ] [Spin Bug Lite](../vst3go-plugins/plugins/modulation/spin-bug-lite/README.md)
  - [x] Compare 198 Win32 renders across ten routes and six editable slots.
        Verify queued changes, fixed LFO timing, SDK validation, and four
        reopened REAPER projects.
  - [x] Port the December 2009 Win32 editor on HWND and verify 17 paired
        captures. Confirm the January 2011 Win64 edition uses host controls.
  - [ ] Verify the published Win64 callbacks that rendered silence and
        native Windows and macOS DAWs. Finish editor parity in Phase 7.8.
- [ ] [StkChorus](../vst3go-plugins/plugins/modulation/stkchorus/PORT.md)
  - [x] Compare 192 renders across the released and retained Win32
        binaries. Verify stereo delay, rate and depth changes, the Long
        preset's 600 ms value, and three phase-aligned REAPER reopens.
        Validate the class and cross-build for Windows x64.
  - [ ] Verify the original editor, artwork permissions, VST3 double
        processing and physical Windows and macOS hosts.
- [ ] [Vibrato](../vst3go-plugins/plugins/modulation/vibrato/PORT.md)
  - [x] Compare 654 renders across all six audible Win32 and Win64
        originals. Verify pitch excursion, the fixed LFO clock, rate and
        depth changes, and three phase-aligned REAPER reopens. Validate
        the VST3 class and cross-build for Windows x64.
  - [ ] Verify the early Win64 no-write release, original editor,
        artwork permissions, VST3 double audio and native hosts.

#### Delay

- [ ] [DegradingDelay](../vst3go-plugins/plugins/delay/degradingdelay/PORT.md)
  - [x] Match 234 stereo renders exactly, including crossed routing,
        the held feedback tap, rate-order effects and live delay resize.
        Verify saved feedback clocks in REAPER and validate the VST3.
  - [x] Match six additional stereo traces for the editor's envelope switch.
  - [ ] Finish Phase 7.8 editor parity and verify native Windows and macOS hosts.
- [ ] [FeedBUG](../vst3go-plugins/plugins/delay/feedbug/testdata/reference/CAPTURE.md)
  - [x] Compare 114 captures per class across the 2004, May 2005 and
        retained April 2005 editions. Verify cabinet morphing from the
        original externally supplied resource, feedback, editable banks,
        and twelve reopened REAPER projects. Validate and cross-build.
  - [ ] Resolve the retained February edition, resource redistribution,
        native editor and physical platform checks.
- [ ] [ModDelay](../vst3go-plugins/plugins/delay/moddelay/README.md)
  - [x] Compare 630 renders across five audible retained editions.
        Verify tap timing, feedback polarity, filtering, the initial
        modulation-rate alias, queued edits, five REAPER reopens and SDK.
  - [x] Verify all six originals use host controls and the Linux VST3
        exposes all seven parameters without a custom editor.
  - [ ] Verify the published x64 no-write callback and native hosts.
- [ ] [Party-Delay](../vst3go-plugins/plugins/delay/party-delay/PORT.md)
  - [x] Compare 186 renders across its four bands, nine filters and
        Bode settings. Verify both editable slots, below-range saved
        values, four reopened REAPER projects and SDK validation.
        Use the shared shifter from [algo-dsp PR #60](https://github.com/CWBudde/algo-dsp/pull/60).
  - [ ] Resolve the variable and nonfinite original Bode captures and
        finish Phase 7.8 editor parity and verify native hosts.
- [ ] [Simple Sample Delay](../vst3go-plugins/plugins/delay/simple-sample-delay/README.md)
  - [x] Compare delay, feedback and timed resize against 72 x86 renders.
        Reopen the three editable Init slots and render exact taps in REAPER.
  - [ ] Verify the original editor and other host platforms.
- [ ] [StkEcho](../vst3go-plugins/plugins/delay/stkecho/README.md)
  - [x] Match 60 stereo renders, including sample-offset edits. Verify all
        five editable programs and exact saved-session taps in Linux REAPER.
  - [ ] Verify the native editor and additional host platforms.
- [ ] [VariableDelay](../vst3go-plugins/plugins/delay/variabledelay/PORT.md)
  - [x] Match 864 stereo captures across six audible original builds
        exactly. Verify zero-delay behavior, sample-rate setup, all
        three editable Init slots, REAPER reopen and SDK validation.
  - [ ] Verify the published x64 no-write build, VST3 double processing,
        editor parity in Phase 7.8 and native Windows and macOS hosts.

#### Pitch

- [ ] [Bode Frequency Shifter](../vst3go-plugins/plugins/pitch/bode-frequency-shifter/testdata/reference/CAPTURE.md)
  - [x] Port the Win32 mono core and the stereo wrappers. Compare 1,008
        captures, including routing, both sidebands and timed edits. The two
        published wrappers are identical and resolve an alternate core filename.
        Initialized frames match within 1.073e-6. Clear both Hilbert histories
        for deterministic output where the originals leave one uncleared.
  - [x] Verify both classes in eight reopened Linux REAPER projects, validate
        all 94 SDK cases and cross-build Windows x64.
  - [ ] Resolve the original x64 no-write and load failures. Verify the
        original custom editor and physical Windows and macOS hosts.
- [ ] [Granular Pitch Shifter](../vst3go-plugins/plugins/pitch/granular-pitch-shifter/README.md)
  - [x] Match 486 stereo captures across three Win32/Win64 originals,
        including sub-minimum factory grain values, effective startup settings
        and sample-offset automation. 480 renders are sample-exact and the
        remaining peak difference is 3.73e-9. Verify all four factory slots and
        one edit in reopened Linux REAPER projects, SDK validation and Win64
        cross-build.
  - [x] Port the published HWND form and match all 17 captures, including
        original factory aliases and the transient stage position.
  - [ ] Finish Phase 7.8 and verify double-processing capability and native
        Windows and macOS hosts.
- [ ] [SoundTouch based Pitch Shifter](../vst3go-plugins/plugins/pitch/soundtouch-based-pitch-shifter/PORT.md)
  - [x] Match 264 renders from the 2010 stereo edition within 2.39e-7,
        including unison, both octave endpoints and automation. Use an
        opt-in, version-checked external SoundTouch 1.4.1 engine. Verify
        SDK validation, REAPER state reopen and 40 native allocation probes.
  - [x] Port the 2010 129 × 128 editor to X11 for the opted-in Linux amd64
        build. Verify pointer edits and saved-project recall in native REAPER.
  - [ ] Resolve the 2009 mono unity and transition differences and obtain
        a matching engine for the retained x64 binary. Finish Phase 7.8 and
        verify the host platforms beyond Linux amd64.
- [ ] [Split Harmonizer](../vst3go-plugins/plugins/pitch/split-harmonizer/PORT.md)
  - [x] Identify and port separate nine-control 2009 and fifteen-control
        2010 classes for Linux amd64. Out of 288 release captures,
        match 216 settled windows within 2.608e-7. Verify both reported
        delays and edited programs in four sample-exact dry REAPER
        reopens, 94 SDK checks, and bounded external engine settings.
  - [x] Capture 46 published states and port both tagged X11 editors.
        Verify original dial travel, stage linking, open-time clamps and
        physical Detune edit and recall in native Linux REAPER.
  - [ ] Resolve the 2010 mid/side and manual short-window differences,
        live transitions, original double audio and in-place behavior,
        and the full ±12,000-cent range. Verify retained no-space
        builds, Phase 7.8 editors and other physical host platforms.
- [ ] [StkPitchShift](../vst3go-plugins/plugins/pitch/stkpitchshift/testdata/reference/CAPTURE.md)
  - [x] Match 194 stereo captures from the published and retained Win32
        builds within 1.193e-7. Verify the unreported 512-sample unity delay,
        two controls, all five editable slots and history through rate and
        activation changes. Three Linux REAPER reopens render sample-exact.
        Pass SDK validation and cross-build Windows x64.
  - [ ] Verify the original editor and native hosts. Both originals process
        double-precision audio at the same unity delay. The port uses float32.

#### Reverb

- [ ] [ConvoFX](../vst3go-plugins/plugins/reverb/convofx/README.md)
  - [x] Verify all 40 stereo IRs against the website binaries and match 64
        audible cases within 1.863e-9. Reopen four sessions in Linux REAPER
        and verify 64, 2,048 and 65,536 samples of delay compensation.
        Validate the SDK class, cross-build Windows x64 and keep all 32
        ConvoFXLite regression renders sample-exact.
  - [x] Port the published 242 × 128 Windows editor with all 40 IR slots.
        Match 16 original panels and verify scale, edits and state.
  - [ ] Verify original live IR and damping transitions and live latency
        changes, and resolve the retained editions that fail under Wine.
        Finish platform coverage in Phase 7.8. Keep the original local
        impulse-response contract pending redistribution permission.
- [ ] [ConvoFXLite](../vst3go-plugins/plugins/reverb/convofxlite/README.md)
  - [x] Compare the ten local release IR pairs, finite settings and tails.
        Reopen settings and verify three latency orders in REAPER on Linux.
  - [x] Port the published 242 × 128 HWND editor. Match all 15 panels
        at equivalent settings and verify scale, gesture and state.
  - [ ] Verify live latency changes and remaining edition and platform
        parity in Phase 7.8. Establish impulse redistribution permission.
- [ ] [Dynamic Convolution Plugin](../vst3go-plugins/plugins/reverb/dynamic-convolution-plugin/README.md)
  - [x] Identify the January 2005 ZIP, installer, and separate retained
        profiler DLL. Match 246 original renders sample-exact, including
        84 original profile imports, and verify four Linux REAPER recalls,
        both SDK configurations, and Windows x64 cross-build.
  - [x] Capture all three original forms and verify the installer and
        profiler live profile picker and tap and step dimensions.
  - [ ] Confirm redistribution permission and resolve live profile and
        state handling before porting the exact editors in Phase 7.8.
- [ ] [Freeverb](../vst3go-plugins/plugins/reverb/freeverb/testdata/reference/CAPTURE.md)
  - [x] Port the 2008 ZIP and 2009 release classes. Replay 567 comparable
        windows from six Win32 originals, with 198 for the two released
        classes within 9.32e-10. Match 12 timed Freeze and damp cases
        sample-exact. Verify eight Linux REAPER reopens, both SDK classes,
        and Windows x64 cross-build. Use algo-dsp PR #61.
  - [x] Port both published HWND editors and confirm that the 2008 ZIP
        supplies its own original form, with stale dial presentation.
  - [ ] Resolve original x64 no-write and load failures, finish editor
        parity in Phase 7.8, and verify physical Windows and macOS hosts.
        The port initializes resized delay history and caps damping where
        the original emits non-finite audio.
- [ ] [Plate Reverb](../vst3go-plugins/plugins/reverb/plate-reverb/PORT.md)
  - [x] Port all three modulation variants. Match 388 stereo captures
        from four originals within 2.84e-7, including automation,
        rate changes, activation and in-place buffers. Verify six
        Linux REAPER reopens at the tank clock, 141 SDK checks, and the
        Windows x64 cross-build.
  - [x] Port the three Windows editor variants and verify interaction in
        the original and VST3 editors under Wine.
  - [ ] Finish editor parity in Phase 7.8 and verify native Windows and
        macOS hosts. The original double callbacks leave buffers untouched.
- [ ] [StkReverb](../vst3go-plugins/plugins/reverb/stkreverb/PORT.md)
  - [x] Match all five algorithms on 420 installer, retained, in-place
        and pre-open captures within 1.193e-7. Confirm stereo tap timing and
        tails, valid setup ordering, and active and inactive program edits
        in a reopened Linux REAPER project. Pass SDK checks and Windows
        x64 cross-build.
  - [ ] Verify the original editors, high-rate pre-open failure, original
        double processing, and physical Windows and macOS hosts.

#### Spectral processing

- [ ] [Noise Reduction](../vst3go-plugins/plugins/spectral/noise-reduction/README.md)
  - [x] Identify three published containers and replay 198 original
        captures. Port the audible Win32 edition, including training,
        22 windows and four editable slots. Verify 84 aligned Go
        comparisons, 42 exact VST3 block pairs, six direct ABI renders,
        three Linux REAPER reopens at 24,576 samples of compensation,
        SDK checks and Windows x64 cross-build.
  - [x] Port the published Win32 editor to HWND with the licensed original
        artwork. Match all 26 capture pairs and verify host scaling.
  - [ ] Resolve exact trained-signal parity, including the Rectangle
        case at 0.02644 peak and 3.58% relative RMS. Verify the distinct
        retained Win32 response and original Win64 no-write callbacks.
        Finish edition and platform parity in Phase 7.8.
- [ ] [Spectral Gate](../vst3go-plugins/plugins/spectral/spectral-gate/PORT.md)
  - [x] Match 114 original captures at recorded tolerances. Verify all
        22 windows, seven controls, fixed latency, stereo isolation, Linux
        REAPER state, the SDK class, and Windows x64 cross-build. Use
        the measured gain and detector timing from algo-dsp PRs #62 and #63.
  - [x] Match the published Windows editor in all 18 original comparison
        states under Wine, including the native window selector popup.
  - [ ] Resolve live FFT-order transitions and the quantified fast-control
        and mixed DC/tone differences. Finish editor parity in Phase 7.8
        and verify native Windows and macOS hosts.

### 7.4 Spatial processing, instruments and MIDI

- [x] Check channel order, matrix coefficients, HRTF selection and IRs.
      Reproduce instrument note handling, velocity, voice allocation, sample
      loading, tuning and envelopes. Check MIDI behavior at block edges.
      Edition-specific source, editor and host limits are recorded below.

#### Spatial processing

- [ ] [Digital Crosstalk Cancellator (DCC)](../vst3go-plugins/plugins/spatial/digital-crosstalk-cancellator-dcc/PORT.md)
  - [x] Identify the matching 2007 installer and retained Win32 DLL.
        Verify independent Left and Right editor controls, zero latency,
        and 36 sample-exact audible captures. Reopen all four routing
        states in Linux REAPER, pass SDK checks and cross-build Windows x64.
  - [x] Match both 368 × 150 release descriptors and eight editor captures.
        Verify the one-click lag between each check mark and audio routing.
  - [ ] Locate the original Pascal entry point, confirm form permission
        and verify the exact native editor in Phase 7.8. Original float32
        replacing and double callbacks leave the probed buffers untouched.
- [ ] [DualWideBug](../vst3go-plugins/plugins/spatial/dualwidebug/README.md)
  - [x] Port the published and retained FIRs with respective 27- and
        22-sample dry delays. Match 216 original captures within 2.981e-8.
        Verify three editable programs, five Linux REAPER reopens, both
        SDK classes, and Windows x64 cross-build.
  - [x] Capture both 206 × 320 panels and verify the frequency slider,
        width behavior and published Graphics32 warning under Wine.
  - [ ] Verify host setters and the published width controls on native
        Windows. Establish artwork reuse and port both forms in Phase 7.8.
- [ ] [Headphone Mix](../vst3go-plugins/plugins/spatial/headphone-mix/PORT.md)
  - [x] Verify stereo crossfeed in the installer and right-input duplication
        in the retained Win32 and Win64 editions. Match 288 captures within
        5.961e-8. Verify three models and polarity in four Linux REAPER
        reopens, both SDK classes, and Windows x64 cross-build.
  - [ ] Resolve the older retained Win32 host-setter behavior and verify
        physical Windows and macOS hosts.
- [ ] [HRTF 3D](../vst3go-plugins/plugins/spatial/hrtf-3d/PORT.md)
  - [x] Verify the 2007, 2009 and retained legacy classes against external
        checksum-verified impulse sets. Match 67 original captures both
        in-place and out-of-place within 3.726e-8. Reopen six Linux REAPER
        projects, verify 64- and 512-sample compensation, pass 141 SDK
        checks and cross-build Windows x64. Live direction changes use
        [algo-dsp PR #64](https://github.com/CWBudde/algo-dsp/pull/64).
  - [x] Capture the three loadable 307 × 284 editors, their camera and
        measurement overlay behavior, and the exact shared head model.
  - [ ] Verify the later VSTPack DLLs, which fault before returning a
        descriptor under Wine. Establish model reuse permission and
        finish the native editors in Phase 7.8.
- [ ] [PhaseBug](../vst3go-plugins/plugins/spatial/phasebug/PORT.md)
  - [x] Port the stereo and mono installer classes. Compare 84 installer
        captures within 2.43e-7 and the 84 collection captures within
        3.78e-5. Reopen eight Linux REAPER projects with 3,072-sample
        compensation, pass 94 SDK checks and cross-build Windows x64.
  - [x] Capture 46 frames across both channel layouts and both releases.
        Verify the rings, stereo mode, mono fade and stereo detect action.
  - [ ] Confirm artwork reuse and verify the detector DSP, host behavior
        and old project migration. Finish native editors in Phase 7.8.
- [ ] [Quadrophonics](../vst3go-plugins/plugins/spatial/quadrophonics/PORT.md)
  - [x] SQ encode and decode. Match 60 published references within
        2.981e-7 and verify the 768-sample compensated quad/stereo routing.
  - [x] QS encode and retained decode. Match 60 audible captures within
        3.577e-7. Verify the encoder's 768-sample compensation and the
        retained decoder's explicit zero-latency four-channel matrix.
        Reopen all four classes in Linux REAPER, pass 188 SDK checks
        and cross-build Windows x64.
  - [x] Capture all six static original editors and port the four matching
        HWND panels. Verify eight pixel-identical pairs and 2× views.
  - [ ] Verify native hosts and the alternate retained SQ decoder.
        Both published QS decode callbacks leave all probed output
        buffers untouched. Finish editor platform coverage in Phase 7.8.
- [ ] [Quadropolis](../vst3go-plugins/plugins/spatial/quadropolis/PORT.md)
  - [x] Verify the published 2004 right-ear-only and 2010 binaural classes
        using external checksum-verified HRTFs. Match 270 reference
        captures within 5.018e-8 and verify 512-sample compensation in
        both Linux REAPER reopens. Pass 94 SDK checks and cross-build
        Windows x64.
  - [x] Capture both released panels and port the 2010 Windows view.
        Match both original captures and verify scale and reattachment.
  - [ ] Verify physical ASIO, native hosts and the 2004 HRTF picker
        data contract in Phase 7.8. Both retained VSTPack binaries fail
        during ordinary Wine effOpen.
- [ ] [Simple Crosstalk Cancellation](../vst3go-plugins/plugins/spatial/simple-crosstalk-cancellation/PORT.md)
  - [x] Match 432 float32 captures from the published Win32 and retained
        Win32 and Win64 DLLs within 4.173e-7. Verify 18 original double
        captures against the widened float32 model, two editable programs,
        four Linux REAPER reopens, 47 SDK checks and the Windows x64 build.
  - [x] Port the published 665 × 281 HWND form and verify twelve matched
        capture pairs, edits, state and reopening under Wine.
  - [ ] Finish retained editor and platform parity in Phase 7.8 and verify
        native hosts. The VST3 runtime exposes float32 audio.
- [ ] [Spinbug](../vst3go-plugins/plugins/spatial/spinbug/PORT.md)
  - [x] Port the public installer, BetaBugs collection and retained
        loose classes. Match 840 complete finite renders and six
        prefixes within 7.898e-7, verify timed changes in the ABI and
        four Linux REAPER reopens, pass 141 SDK checks and cross-build
        Windows x64. Recheck Spin Bug Lite after sharing its cascade.
  - [x] Capture 60 editor states from four Win32 binaries. Verify
        edition-specific speed drags, Type and Colour selection, Ctrl
        behavior and program recall.
  - [ ] Verify the retained installer's non-finite Old One behavior
        on a native host. Resolve artwork and font reuse permission
        for the exact editor in Phase 7.8.
- [ ] [Surround to Stereo](../vst3go-plugins/plugins/spatial/surround-to-stereo/PORT.md)
  - [x] Port the 2005 and 2006 six-input editions using five local
        checksum-verified profiles. Match 134 unchanged release captures
        and 32 profile comparisons within 1.491e-8. Verify 512-sample
        compensation in three Linux REAPER reopens, 94 SDK checks and
        the Windows x64 cross-build.
  - [x] Capture the distinct 2005 and 2006 image-only editor panels.
        Verify click, reopen and Setup 5 rendering behavior under Wine.
  - [ ] Verify native hosts and the legacy custom HRTF import route.
        The 2006 original changes the displayed program while keeping
        Setup 1 active. The port applies the selected local setup.
        Establish panel artwork permission in Phase 7.8.
- [ ] [Tina-Turner](../vst3go-plugins/plugins/spatial/tina-turner/PORT.md)
  - [x] Identify the single-Angle April 2005 installer. Match 252 original
        replacements and accumulating captures within 4.553e-21. Verify
        untouched silence and explicit 0° across three Linux REAPER
        project reopens, 47 SDK checks and the Windows x64 cross-build.
  - [x] Capture the original 245 × 269 editor and verify attachment,
        rotation, automation and reopening under Wine.
  - [ ] Verify native hosts and the physical crossed rear-speaker wiring.
        Establish portrait reuse permission before porting the editor.

#### Instruments and vocoders

- [ ] [2-Oszillator Synth](../vst3go-plugins/plugins/synth/2-oszillator-synth/PORT.md)
  - [x] Verify the byte-identical 2009 installer and archive. Match
        240 deterministic original renders and 36 direct VST3 ABI
        renders within 6.706e-8, with separate RMS comparisons for noise.
        Reopen four Linux REAPER projects and verify timestamped MIDI,
        inactive factory slot edits, 47 SDK checks and Windows x64.
  - [x] Port the 498 × 189 2009 editor to HWND. Match all 28 original
        captures and verify editor-generated audio, MIDI and saved state.
  - [ ] Finish edition and platform parity in Phase 7.8 and verify native
        hosts. The original double callbacks leave the buffers untouched.
- [ ] [FunKEYS](../vst3go-plugins/plugins/synth/funkeys/PORT.md)
  - [x] Identify the byte-identical website and retained archive. Port
        the retained Wurley voice with local checksum-verified wavetables,
        eight-voice stealing and sample-offset CC126. Verify the reopened
        Linux REAPER MIDI render, 47 SDK checks and Windows x64 cross-build.
  - [ ] Verify published audio parity and the original editor on native
        hosts. Both Win32 callbacks raise a range exception at the second
        output, including on the first silent block under Wine.
- [ ] [Simple Sampler](../vst3go-plugins/plugins/synth/simple-sampler/PORT.md)
  - [x] Match 18 published Win32 and 12 VST3 ABI renders bit-for-bit.
        Reopen the sine and loaded WAV sessions in Linux REAPER after
        moving the source WAV. Verify the file picker, persisted sample,
        47 SDK checks and Windows x64 cross-build.
  - [x] Verify both original editor layouts. Capture the path field,
        waveform, chooser, pointer and keyboard MIDI, and the original
        blank panel on reopen with the loaded WAV still active.
  - [x] Match all nine published editor frames and eight UI audio blocks
        with the Windows VST3 editor. Verify outgoing MIDI, playable piano,
        sample-path editing and the original blank panel on reattachment.
  - [ ] Finish Phase 7.8 editors and verify retained Win64 audio and
        native hosts. AIFF is silent in Wine and AU selection stalled.
- [ ] [Simple Sine Synth](../vst3go-plugins/plugins/synth/simple-sine-synth/README.md)
  - [x] Measure both 2009 binary releases. Port the audible oscillator from
        the retained Delphi source and verify MIDI, keyboard and state on Linux.
  - [x] Verify CC126 at its sample offset in the ABI and a reopened REAPER
        session. Confirm that CC123 leaves held notes active.
  - [ ] Verify native Windows and macOS editors.
- [ ] [Vocoder](../vst3go-plugins/plugins/synth/vocoder/PORT.md)
  - [x] Recover the published 32-band filter bank and MIDI carrier.
        Match 54 captures within 1.193e-7 and verify the dry and wet
        Linux REAPER reopens, CC126, 47 SDK checks and Windows x64.
  - [x] Port the published 262 × 142 Windows editor. Match 18 original
        captures and verify native controls, piano audio and state.
  - [ ] Finish platform and edition parity in Phase 7.8. The later
        Win32 and Win64 builds raise Delphi exceptions before returning
        a descriptor under Wine.

### 7.5 Analysis, utilities, educational, hosting and other plugins

- [ ] Validate meter scales, detector timing and readouts against known
      signals. Exercise actual host/external I/O, scripts, GUIs and interactive
      behavior as applicable. Record host or hardware dependencies per product.
  - [x] Compare the working release paths against original meters, audio,
        event and script traces. Check Linux REAPER recall and run saved-state
        and editor probes where the product provides those interfaces.
  - [ ] Verify physical ASIO I/O, native Windows and macOS DAWs, and the
        original controls and assets listed in the product notes.

#### Analysis

- [ ] [Barberpole Tuner](../vst3go-plugins/plugins/analysis/barberpole-tuner/PORT.md)
  - [x] Match 384 published mono captures within 3.726e-9 and compare
        the 256-column phase history. Verify the 274 × 90 X11 strip,
        H-string gesture and two reopened REAPER beat magnitudes,
        47 SDK checks and Windows x64 cross-build.
  - [ ] Verify retained DLLs that timed out in Wine, native Windows
        and macOS hosts, and the original textured editor and fonts.
- [ ] [BetaMeta](../vst3go-plugins/plugins/analysis/betameta/PORT.md)
  - [x] Identify the 2005 Win32 release and archived copies. Match 72
        stereo passthrough cases, 63 calibrated positions on each meter,
        and 16 RMS steps. Exercise the 454 × 187 X11 view and reopen
        Peak and RMS projects in Linux REAPER with exact audio, 47 SDK
        checks and a Windows x64 cross-build.
  - [ ] Verify original skins and native Windows and macOS meter views.
- [ ] [StereoMeterVST](../vst3go-plugins/plugins/analysis/stereometervst/PORT.md)
  - [x] Identify the website release and the misnamed retained
        Surround to Stereo payload. Verify 252 stereo captures, visible
        program settings, four plot directions and stretch in the
        original editor. Reopen a Linux REAPER session with the
        200 × 220 X11 plot, 47 SDK checks and Windows x64 build.
  - [ ] Verify native Windows and macOS views, original pixel smoothing,
        artwork, blend and alternate update modes.
- [ ] [Third-Octave Analyser (VST-Plugin)](../vst3go-plugins/plugins/analysis/third-octave-analyser-vst-plugin/PORT.md)
  - [x] Port the published and retained measurement paths and compare
        90 captures. Published readouts match exactly. Retained Win64
        matches within 0.00271 dB. Verify both Linux X11 views and saved
        settings, 94 SDK checks and Windows x64 cross-build.
  - [ ] Verify native live chart motion, Windows and macOS views, and
        the retained Win32 floor and decay discrepancy.
- [ ] [TunaBUG](../vst3go-plugins/plugins/analysis/tunabug/PORT.md)
  - [x] Verify 90 exact audio passthrough cases and 96 original tuner
        positions within two pixels. Exercise both custom controls and
        the live 300 × 192 X11 needle in a reopened Linux REAPER session,
        pass 47 SDK checks and cross-build Windows x64.
  - [ ] Verify the 96 kHz low-string case that faults in Wine, native
        Windows and macOS hosts, standalone ASIO and Winamp.

#### Utilities and MIDI

- [ ] [Audio2Midi Trigger](../vst3go-plugins/plugins/utility/audio2midi-trigger/PORT.md)
  - [x] Compare 98 original audio and MIDI cases. Preserve duplicate
        ordered Note Ons at offset zero, including zero velocity, and
        verify note and velocity recall in REAPER. Pass 47 SDK checks and
        cross-build Windows x64.
  - [ ] Verify native Windows and macOS hosts. The published Win64 VST2
        callback left output untouched and emitted no events under Wine.
- [ ] [Dither & Noiseshaper](../vst3go-plugins/plugins/utility/dither-noiseshaper/PORT.md)
  - [x] Port the published IIR and retained Win32 IIR and FIR editions.
        Verify 552 original captures, 12 sample-exact seeded sequences
        and three sample-exact REAPER reopens. Pass 141 SDK checks and
        cross-build Windows x64.
  - [ ] Verify native Windows and macOS hosts and the retained Win64 FIR
        no-write behavior outside Wine. Reconcile the recorded rounding
        differences in the retained IIR binaries.
- [ ] [PhaseAdjustment](../vst3go-plugins/plugins/utility/phaseadjustment/PORT.md)
  - [x] Port the working retained Win32 edition with six editable slots
        and measured latency of 1,152 samples. Match 84 reference captures
        and five compensated REAPER reopens. Pass 47 SDK checks and
        cross-build Windows x64.
  - [x] Verify the early host-panel edition and locate the licensed
        192 × 192 form in both retained custom binaries. Confirm all five
        later binaries return descriptors and fault inside effOpen in Wine.
  - [ ] Verify the later originals on native Windows or build a reproducible
        retained edition. Establish matching audio, controls and state, and
        finish the custom editor in Phase 7.8.
- [ ] [VST Host Opcode Logger](../vst3go-plugins/plugins/utility/vst-host-opcode-logger/PORT.md)
  - [x] Identify the released DVOL and retained DVOl editions. Check
        108 original float32 buffers and three double callback probes,
        dated local logs, and ordered VST3 lifecycle and parameter calls.
        Reopen both Linux REAPER projects, exercise the 374 × 277 X11
        slider and readout, pass 94 SDK checks and cross-build Windows x64.
  - [ ] Verify native Windows and macOS views and the retained Win32
        audio capture failure. Published and retained Win64 VST2
        buffers remain untouched. VST3 provides silent output.
- [ ] [VST Pascal Script](../vst3go-plugins/plugins/utility/vst-pascal-script/PORT.md)
  - [x] Compare 90 compiled-script captures across five original files.
        Verify the Linux X11 chooser and compile controls and two
        sample-exact REAPER reopens after moving the source. Pass
        47 SDK checks and cross-build Windows x64.
  - [x] Verify dry-state recall in an open view. Destroy the X11 parent
        before the child and verify timer cleanup, resize rejection and
        reattachment in a C host.
  - [ ] Verify broader Delphi PascalScript syntax, original edit widget
        styling, original VST2 chunk import and native Windows and macOS.
        VST3 recompiles saved source on recall. The original stayed dry
        after chunk restore until recompilation.

#### Hosting

- [ ] [Plugin Wrappers](../vst3go-plugins/plugins/hosting/plugin-wrappers/README.md):
      the wrapper plugins produced by the VST Plugin Oversampler, Split Plugin
      Creator and VST Plugin Merger (Delphi `Oversampler Template`,
      `Split Template` and `Custom Wrapper`).
  - [ ] Decide between creator-tool bundles that carry the child plugin in
        `Contents/Resources` and runtime child selection. Decide whether
        VST2 children are in scope.
  - [ ] Generalise the Sidechain Compressor's nested detector host into a
        shared hosting layer for VST3 children, including the child editor.
  - [ ] Port the DAV IIR up/down-sampler (orders up to 16, Butterworth and
        Chebyshev I characteristics) to algo-dsp. Port the 13 split modes.
  - [x] Capture native and generic child views in the original
        Oversampler and Split templates. Verify the original Merger
        creator's generated layout and child parameter order.
  - [ ] Compare the VST3 wrapper runtime against those original views
        under Wine and in REAPER after the hosting layer lands.
- [ ] [VST interfaced ASIO-Host](../vst3go-plugins/plugins/hosting/vst-interfaced-asio-host/PORT.md)
  - [x] Identify five distributed editions. Capture both released
        editor layouts and verify driver selection, the checkbox and
        reopening with the retained dummy driver. Verify 45 latency
        cases and software stereo exchange with zero allocations.
  - [ ] Establish a working native Windows driver and physical loopback
        before registering a VST3 class. One retained driver rejects
        buffer creation. The other starts in Wine without delivering
        any callbacks.

#### Other effects

- [ ] [Ather](../vst3go-plugins/plugins/misc/ather/PORT.md)
  - [x] Verify four measured editions and 92 original captures, including
        release-specific Preview and gain. Match 12 VST3 automation traces
        within 1.49e-8 and four REAPER renders sample-for-sample. Pass 188
        SDK checks and cross-build the Windows HWND editor.
  - [ ] Verify native Windows and macOS DAWs and original skin details.
- [ ] [Audio Amelioration](../vst3go-plugins/plugins/misc/audio-amelioration/PORT.md)
  - [x] Compare 550 original captures and port the published and retained
        chains. Match published audio within 3.58e-7 and retained Win64
        within 1.63e-5. Reopen speaker and headphone projects in REAPER
        with exact audio. Pass 94 SDK checks and cross-build Windows x64.
  - [x] Port both Windows editor layouts and match all 70 original
        captures under Wine, including both live spectrum probes.
  - [ ] Verify retained Win32 ambience clipping and native DAW behavior.
        Finish editor parity in Phase 7.8.

#### Educational processors

- [ ] [ChunkDemo](../vst3go-plugins/plugins/education/chunkdemo/PORT.md)
  - [x] Match 198 published and retained renders within 2.87e-7. Verify
        the shared granular core against its 486 existing references.
        Restore four edited controls and Preset 2 in Linux REAPER. Pass
        47 SDK checks and cross-build Windows x64.
  - [ ] Finish Phase 7.8 editor parity and verify native Windows and macOS
        DAWs. The port saves active controls. The original echoed preset
        chunks without updating its live DSP.
- [ ] [Compander](../vst3go-plugins/plugins/education/compander/PORT.md)
  - [x] Match 360 original buffers bit for bit. Verify both quantisation
        modes and the native 611 × 226 controls in Linux REAPER reopens
        and in a Win64 HWND fixture under Wine. Pass 47 SDK checks.
  - [ ] Verify the original artwork, HiDPI scaling and physical Windows
        and macOS DAWs.
- [ ] [Sigma Delta](../vst3go-plugins/plugins/education/sigma-delta/PORT.md)
  - [x] Match all 62 published converter captures sample for sample,
        including native calibration and dither. Verify three exact Linux
        REAPER reopens, finite output and both editable Init slots through
        framework state. Pass 47 SDK checks and cross-build Windows x64.
  - [ ] Verify selection of the second identically named Init slot in
        REAPER and native Windows and macOS DAWs. The retained DLL and
        installer payload identify as Surround to Stereo.

#### Games

- [ ] Tetris
  - [x] Identify the published source and the website archives
        `VST/Tetris.zip` and `VST/7z/Tetris.7z`. The
        catalog identifies this as a clone of the existing game, and
        `TetrisUnit.pas` credits its game core to Arnaud Celermajer.
  - [ ] A faithful recreation of the existing Tetris game remains
        outside the implementation scope. No VST3 game class is registered.

### 7.6 Acceptance for every published class

- [ ] Trace the original Delphi project, processor, form resources and
      factory programs for each edition. Compare each `algo-*` candidate against
      the original topology and coefficients. Implement missing reusable DSP
      upstream and verify it against reference vectors.
  - [x] Reconcile the 136 product entries with the published and retained
        evidence in their port notes. Record measured source identities,
        usable editions and upstream dependencies, including the pinned
        algo-dsp revisions through PR #64.
  - [ ] Resolve the separately listed source, licensed reference and
        author permissions where the retained evidence is incomplete.
- [ ] Capture original renders with source version, input, preset, rate, block
      size, routing and latency alignment. Set tolerances per measured behavior.
      Compare null residuals for deterministic paths, and use spectral/time
      measures and listening checks where exact cancellation is inappropriate.
  - [x] Record capture and replay conditions, per-edition comparisons and
        selected deterministic, spectral and timing measurements in the
        product notes and reference tests.
  - [ ] Repeat the original cases that faulted, returned nonfinite samples
        or left buffers untouched on the native platforms listed by product.
- [ ] Exercise silence, tails, bypass, automation, reload and non-finite
      output checks at multiple supported rates and block sizes. Measure audio
      callback allocations and CPU at the most demanding supported setting.
  - [x] Run the combined runtime race, C host and SDK suite, vet and lint.
        Verify Windows x64 exports. Run the companion tagged race and vet
        suite with the recent captured reference sets.
  - [x] Measure the available Linux companion audio benchmarks. The
        measured callback cases report zero allocations.
  - [x] Run the Steinberg validator and pluginval at strictness 10 for all
        132 projects on Linux x86_64 and macOS arm64: silence, automation,
        state restore and non-finite checks at 44.1, 48 and 96 kHz with blocks
        of 32 to 1024. The failures are tracked in 7.7.
  - [ ] Fill the remaining class-specific stress and worst-case performance
        coverage, including settings and hosts with open parity gates.
- [ ] Compare the original and ported editor at matched size and parameter
      state, including meters, interaction, readouts and HiDPI behavior. Record
      validation results for each class and supported host platform.
  - [x] Record Linux REAPER and isolated Wine checks with their tested
        editors, programs, host versions and original pixel dimensions.
  - [ ] Complete the remaining native Windows and macOS editor comparisons
        and hardware-dependent checks listed by product.
  - [ ] Close the [original editor parity checklist](#78-original-editor-parity)
        for every applicable class and edition.
- [x] Document known unresolved source identity, original assets, reference
      binaries or differences before marking the corresponding port complete.

### 7.7 Stress-test findings (2026-11-26)

All 132 projects were built and run through Steinberg's validator and pluginval
(strictness 10; 44.1, 48 and 96 kHz; blocks 32 to 1024) on Linux x86_64 and
macOS arm64. The validator passed 122 on both platforms. pluginval passed 111 of
131 on Linux and 109 of 132 on macOS. Results, seeds and per-plugin rows are in
[`docs/research/stress-2026-11-26.md`](../vst3go-plugins/docs/research/stress-2026-11-26.md).
Re-run with `vst3go-plugins/scripts/stress.sh`.

- [ ] Make the data-dependent plugins loadable. Electri-Q registers no class
      without `ELECTRIQ_NATIVE_FACTORY_BANK`. Valuable EQ, ConvoFX, ConvoFXLite,
      HRTF 3D, Quadropolis, Surround to Stereo, FunKEYS, SoundTouch Pitch Shifter
      and Split Harmonizer cannot be instantiated without their `VST3GO_*`
      data. In a DAW they show up as nothing.
  - [ ] Decide per product where the data comes from: shipped in the bundle's
        `Contents/Resources`, generated on first run from the original
        download, or user-supplied. Licensing decides for the sampled
        third-party data (Valuable EQ, HRTF sets, impulse responses).
  - [ ] Register every class unconditionally. Without data, show a clear
        "data missing" state (editor message, silent or bypassed output)
        instead of failing to load.
  - [ ] Split Harmonizer: a default build without the `soundtouch141` tag
        exports no `ModuleEntry`. Either drop the tag requirement or exclude
        the project from default builds explicitly.
  - [ ] Add data fixtures to the stress run and repeat the validator and
        pluginval runs for all ten.
- [x] Fix NaN, Inf and subnormal output under parameter automation. All nine
      plugins contain Butterworth or Linkwitz-Riley sections. Exciter,
      2-Band Distortion, Simple Linkwitz-Riley Crossover, Bass Extender, Dual
      Linkwitz-Riley Filters, Multiband Compressor, SubBoost, Butterworth Filters
      and Rubberfilter (the last only seen on macOS, seed `0x3058512`).
      Fixed in vst3go-plugins#1 and algo-dsp#65.
  - [x] Reproduce each with its logged pluginval seed. Add a Go test per plugin
        that sweeps random parameter values at 44.1, 48 and 96 kHz and fails on
        non-finite or subnormal output. Every logged seed fails on the old
        bundle and passes on the fixed one. The exception is Rubberfilter's
        Linux seed, which passed before as well; its macOS seed `0x3058512`
        discriminates. `internal/automationsweep` and a
        `TestAutomationSweepStaysFinite` per plugin failed for all nine before
        the fix.
  - [x] Fix the shared causes in `internal/linkwitzriley`,
        `internal/davbutterworth` and, upstream, `algo-dsp/dsp/filter/design`:
        cutoffs at or above Nyquist, high orders and coefficient changes that
        leave stale state. Clamp where the original clamped, and keep
        faithful behaviour inside the original ranges. The cutoff stays
        unclamped, as in the original; no parameter range reaches Nyquist. The
        three filters now behave alike. Each section carries its share of the
        gain, so retained state stays at signal level. An order change clears
        the state, output above +80 dBFS restarts the filter, and output below
        about -600 dBFS is flushed. Static responses are unchanged, and every golden and impulse test still
        passes.
  - [x] Re-run the Automation test for the nine with fresh seeds. With
        `scripts/stress.sh`, the validator and pluginval (strictness 10) pass
        all nine on Linux, with editor tests under Xvfb, and on macOS arm64.
- [ ] Look at a section topology that stays bounded under fast coefficient
      changes, such as a coupled-form or state-variable cascade. The
      +80 dBFS restart prevents non-finite output, but periodic cutoff jumps
      between the range extremes every 32 samples still pump an order-8 or
      higher direct-form cascade until it restarts, which is audible as a
      burst. The original has the same weakness. Keep it only if the golden
      tests stay within their tolerances.
- [ ] Flush subnormals in plain processing. Linear Phase Butterworth and
      Simple Linear Phase Linkwitz-Riley Filter fail only at 48 kHz, and
      Variable Delay only at block size 64 (48 and 96 kHz), on both platforms.
      Decide whether to flush in the shared FIR/delay code or per product.
- [ ] Fix Party-Delay's NaN output on macOS arm64. Every audio processing case
      fails at every rate and block size, while Linux amd64 passes. Check
      uninitialised state, architecture-dependent maths and races; add a
      regression test that runs on both architectures.
- [ ] Decide whether the twelve plugins that refuse the validator's extreme
      rates (1234.568 Hz and 1234567.8 Hz) should accept any rate. VST3 allows
      refusing, so this is low priority. Chunk Demo also refuses the low rate.
- [ ] Add the validator and pluginval stress run for every project to CI
      on Linux (Xvfb) and macOS. Include the AppKit fixture on a macOS runner.

### 7.8 Original editor parity

Match the look and behavior of the original editor for every cataloged plugin
class and edition. Keep the DAW's generic parameter panel for editions whose
original used a host-provided UI. Track the work in the per-product notes
linked in Sections 7.1–7.5 and the [companion catalog](../vst3go-plugins/CATALOG.md).

Every editor is written in Go: one `editorkit` editor per plugin serves X11,
HWND and Cocoa, with the platform work in vst3go's `pkg/ui/native`. This
holds for new editors from their first platform and for every change to an
existing one. Editors that still carry C or Objective-C move to Go under
[7.8.8](#788-editor-c-removal) before or together with their next parity
work. The companion's `scripts/check-editor-c.sh` rejects new editor C.

| Platform | Current custom editor coverage | Remaining platform work |
| --- | --- | --- |
| Linux X11 | 2-Band Distortion, 2-Oszillator Synth, Advanced Clipper, Amp Sim, Ather, Audio Amelioration, Barberpole Flanger, Barberpole Tuner, Bass Baron, Bass Extender, BetaMeta, Bode Frequency Shifter, Bugpass Lite, Butterworth Filters, Chebyshev Filters, Chebyshev Waveshaper, ChunkDemo, Compander, ConvoFX, ConvoFXLite, Decimator, Degrading Delay, Dither & Noiseshaper, Dual Linkwitz-Riley Filters, EeeekU, Enhanced Gate, Exciter, Flanger, Freeverb, Granular Pitch Shifter, Graphic EQ, Hard Knee Compressor, Hum Removal, ITA Phaser, Lightweight Dynamics, Lightweight Feedback Compressor, Lightweight Feedback Limiter, Lightweight Multiband Compressor, Lightweight Soft Knee Compressor, Lightweight Soft Knee Gate, Lightweight Soft Knee Limiter, Lightweight Upward Compressor, Linear Phase Butterworth, Lookahead Limiter, MoogVST, Noise Reduction, Oversampled Tanh, Parametri-Q Lite, Party-Delay, Phase-O-Matic, Phase Rotator, Plate Reverb, QR-Filter, Quadrophonics, Quadropolis (2010), Ring Modulator, Sidechain Compressor, Sigma Delta, Simple Chorus, Simple Compressor (January 2010), Simple Crosstalk Cancellation, Simple Sample Delay, Simple Feedback Compressor, Simple Gate, Simple Limiter, Simple Linear Phase HP and LP, Simple Linear Phase Linkwitz-Riley HP and LP, Simple Sampler, Simple Sine Synth, Soft Knee Feedback Compressor, Soft Knee Feedback Limiter, SoundTouch based Pitch Shifter (amd64 with `soundtouch141`), Spectral Gate, Spin Bug Lite, Split Harmonizer (amd64 with `soundtouch141`), StereoMeter, Stk Chorus, Stk Echo, Stk PitchShift, Stk Reverb, SubBoost, Third Octave Analyser, Tiny-Q, Transient Bug (BugWars), TunaBUG, Variable Delay, Vibrato, Vocoder, VST Host Opcode Logger, VST Pascal Script | Add missing editors and close original-UI gaps in existing editors. |
| Windows HWND | 2-Band Distortion, 2-Oszillator Synth, Advanced Clipper, Amp Sim, Ather, Audio Amelioration, Barberpole Flanger, Barberpole Tuner, Bass Baron, Bass Extender, BetaMeta, Bode Frequency Shifter, Bugpass Lite, Butterworth Filters, Chebyshev Filters, Chebyshev Waveshaper, ChunkDemo, Compander, ConvoFX, ConvoFXLite, Decimator, Degrading Delay, Dither & Noiseshaper, Dual Linkwitz-Riley Filters, EeeekU, Enhanced Gate, Exciter, Flanger, Freeverb, Granular Pitch Shifter, Graphic EQ, Hard Knee Compressor, Hum Removal, ITA Phaser, Lightweight Dynamics, Lightweight Feedback Compressor, Lightweight Feedback Limiter, Lightweight Multiband Compressor, Lightweight Soft Knee Compressor, Lightweight Soft Knee Gate, Lightweight Soft Knee Limiter, Lightweight Upward Compressor, Linear Phase Butterworth, Lookahead Limiter, MoogVST, Noise Reduction, Oversampled Tanh, Parametri-Q Lite, Party-Delay, Phase-O-Matic, Phase Rotator, Plate Reverb, QR-Filter, Quadrophonics, Quadropolis (2010), Ring Modulator, Sidechain Compressor, Sigma Delta, Simple Chorus, Simple Compressor (January 2010), Simple Crosstalk Cancellation, Simple Sample Delay, Simple Feedback Compressor, Simple Gate, Simple Limiter, Simple Linear Phase HP and LP, Simple Linear Phase Linkwitz-Riley HP and LP, Simple Sampler, Simple Sine Synth, Soft Knee Feedback Compressor, Soft Knee Feedback Limiter, SoundTouch based Pitch Shifter (amd64 with `soundtouch141`), Spectral Gate, Spin Bug Lite, Split Harmonizer (amd64 with `soundtouch141`), StereoMeter, Stk Chorus, Stk Echo, Stk PitchShift, Stk Reverb, SubBoost, Third Octave Analyser, Tiny-Q, Transient Bug (BugWars), TunaBUG, Variable Delay, Vibrato, Vocoder, VST Host Opcode Logger, VST Pascal Script | Add missing editors and verify coverage on native Windows. Existing cross-build and Wine evidence is recorded by product. |
| macOS Cocoa | 2-Band Distortion, 2-Oszillator Synth, Advanced Clipper, Amp Sim, Ather, Audio Amelioration, Barberpole Flanger, Barberpole Tuner, Bass Baron, Bass Extender, BetaMeta, Bode Frequency Shifter, Bugpass Lite, Butterworth Filters, Chebyshev Filters, Chebyshev Waveshaper, ChunkDemo, Compander, ConvoFX, ConvoFXLite, Decimator, Degrading Delay, Dither & Noiseshaper, Dual Linkwitz-Riley Filters, EeeekU, Enhanced Gate, Exciter, Flanger, Freeverb, Granular Pitch Shifter, Graphic EQ, Hard Knee Compressor, Hum Removal, ITA Phaser, Lightweight Dynamics, Lightweight Feedback Compressor, Lightweight Feedback Limiter, Lightweight Multiband Compressor, Lightweight Soft Knee Compressor, Lightweight Soft Knee Gate, Lightweight Soft Knee Limiter, Lightweight Upward Compressor, Linear Phase Butterworth, Lookahead Limiter, MoogVST, Noise Reduction, Oversampled Tanh, Parametri-Q Lite, Party-Delay, Phase-O-Matic, Phase Rotator, Plate Reverb, QR-Filter, Quadrophonics, Quadropolis (2010), Ring Modulator, Sidechain Compressor, Sigma Delta, Simple Chorus, Simple Compressor (January 2010), Simple Crosstalk Cancellation, Simple Sample Delay, Simple Feedback Compressor, Simple Gate, Simple Limiter, Simple Linear Phase HP and LP, Simple Linear Phase Linkwitz-Riley HP and LP, Simple Sampler, Simple Sine Synth, Soft Knee Feedback Compressor, Soft Knee Feedback Limiter, SoundTouch based Pitch Shifter (`soundtouch141`), Spectral Gate, Spin Bug Lite, Split Harmonizer (`soundtouch141`), StereoMeter, Stk Chorus, Stk Echo, Stk PitchShift, Stk Reverb, SubBoost, Third Octave Analyser, Tiny-Q, Transient Bug (BugWars), TunaBUG, Variable Delay, Vibrato, Vocoder, VST Host Opcode Logger and VST Pascal Script, with arm64 and amd64 cross-builds where the listed class supports both. | Run the AppKit fixture and native DAW checks. Add the other custom editors. |

Ninety catalog projects have at least one native VST3 editor.
X11, HWND and Cocoa each cover 90 projects. The
[original editor inventory](../vst3go-plugins/docs/research/original-editors.md)
lists native platforms alongside the original evidence for all 137 projects.
At least 34 projects have a custom editor flag or registration in the original
evidence and still await a first VST3 editor.

Progress is tracked per project:

- 7.8.3 lists the 13 editors that existed before 7.8 started.
- 7.8.4 lists the editors first ported during 7.8. A product moves there
  from 7.8.5 when its first platform view lands.
- 7.8.5 lists the projects that still await their first editor.
- 7.8.6 lists the projects and editions that keep the host panel.

A product checkbox stays open until every edition matches the original on
all three platforms and its editor is Go only. The product notes record the
detailed differences.

#### 7.8.1 Original references and edition mapping

- [x] Index retained Delphi entry points, editor forms and available binary
      evidence against all 137 [catalog projects](../vst3go-plugins/docs/research/original-editors.md).
      Each project has an editor classification based on a matched binary or
      retained source. The inventory lists remaining edition, capture and
      licensing gaps.
- [x] Recover editor flags for 14 project families from existing hash-checked
      binary captures. Record which editions advertise a custom editor, which
      use the host panel, and which still need an opened client capture.
- [x] Resolve the 35 remaining project-level classifications from retained
      captures and a fresh ABI sweep. Track exact editions where maker, shell
      IDs, and editor support differ.
- [ ] Inventory every class and edition in its product notes. Identify the
      matching original binary, Delphi form and editor code, and record whether
      the original supplies a custom editor, uses the host panel, or lacks a
      usable reference. Capture the original at its default size and matched
      settings, including alternate pages, dialogs and distinct release skins.
  - [ ] Record the owner or applicable permission for original UI designs and
        assets, including third-party artwork and fonts. Track missing binaries,
        incomplete forms and unresolved permissions on the affected editions.
        Reproduce proprietary designs with the owner's permission and distribute
        original assets only where redistribution is authorized.
- [x] Confirm the classification of Toadstunnel and Hysteresis by opening
      each original. Toadstunnel has a 335 × 89 form and Toadstunnel² has a
      588 × 193 wrapper with the regular editor embedded. All six captured
      Hysteresis DLLs (`RLAY`) reject the direct editor open and use the host
      panel. Its retained 422 × 331 form has no matching released binary.

#### 7.8.2 Native view support and drawing

- [ ] Complete native editor support on Linux, Windows and macOS using the
      existing `IPlugView` bridge. Native embedding, presentation, input,
      timers, the clipboard and native menus and dialogs live in vst3go's
      `pkg/ui/native` and `pkg/ui/editorkit`, written in Go. Each editor's
      layout, drawing, skins, sampled glyph and stock-control assets and drawn
      menus stay in `vst3go-plugins`, also in Go. When an editor needs a
      platform feature that `native` lacks, add it to `native` with tests on
      all three backends instead of writing per-plugin C.
  - [ ] Use [agg-go](https://github.com/CWBudde/agg_go) in the companion for
        advanced drawing, including anti-aliased curves, gradients, layered
        graphics, and animated meters. Use simple drawing and bitmap blits
        for static layouts and controls that need only those primitives.
  - [x] Add the reusable AppKit child attachment and timer. Cross-link both
        VST Host Opcode Logger editions for arm64 and amd64 and add the
        AppKit host fixture.
  - [x] Cross-build the documented Windows editor modules and check the
        VST3 exports. Cross-link the Cocoa modules on arm64 and amd64.
  - [ ] Exercise an `NSView` child in a macOS host. Verify attach, remove,
        reopen, keyboard routing and Retina drawing with VST Host Opcode
        Logger and Simple Delay.

#### 7.8.3 Parity for the editors that predate 7.8

Thirteen projects had a custom editor when 7.8 started: Ather, Barberpole
Tuner, BetaMeta, Compander, EeeekU, Sigma Delta, Simple Sampler, Simple
Sine Synth, StereoMeterVST, Third-Octave Analyser, TunaBUG, VST Host Opcode
Logger and VST Pascal Script.

- [ ] Bring the 13 earlier editors up to parity. Match client dimensions,
      layout, original artwork, typography, colors, control states, meters,
      plots and animation. Match parameter gestures, labels and value
      formatting, menus, keyboard shortcuts, dialogs, and preset and session
      recall.
  - [ ] Close the documented visual gaps in the existing editors, including
        EeeekU's colors, fonts and shapes, Sigma Delta's signal-flow artwork,
        Tunabug's scale and buttons, and BetaMeta's skins. Check each edition
        independently where the reference shows a distinct editor.
  - [ ] EeeekU editor parity.
    - [x] Compare the three published EeeekU editor variants and match the ZIP
          stereo graph readouts and S-key randomization. Verify in Linux REAPER
          and the Win64 HWND probe under Wine. Original artwork by Mully and
          the earlier stereo form still need separate acceptance.
    - [x] Port the current 597 × 308 stereo and 594 × 274 mono editor
          layouts to Cocoa with agg-go response curves. Cross-link
          both architectures and the AppKit fixture. Verify the
          three unchanged X11 frames and repeat the HWND smoke test.
    - [ ] Close the original color, font and shape differences and
          resolve Mully’s artwork and earlier stereo and retained forms.
          Run AppKit and verify the Windows and macOS views in native DAWs.
  - [ ] Ather editor parity.
    - [x] Identify the 277 × 185 installer and retained forms and the
          300 × 200 ZIP form. Verify the four existing X11 views in Linux REAPER.
    - [ ] Establish permission for the BetaBugs skin and logo and match the
          slider, Preview and Noiseprint dialog behavior in each edition.
    - [x] Port the current VST3 controls to Cocoa in all four editions.
          Cross-link the module and AppKit fixture for Intel and Apple
          silicon. Reverify the four X11 views, 92 original audio cases,
          native Linux REAPER recall and the Win64 exports.
    - [ ] Compare against the original skin after reuse permission. Run
          the AppKit fixture at matched scales and verify native DAW recall.
  - [ ] Simple Sampler editor parity.
    - [x] Capture 14 original frames and eight audio blocks. Match five
          released Win32 and retained Win64 editor pairs. Verify the path,
          365 × 73 piano, picker, visible reset and retained audio on reopen.
    - [x] Port the 365 × 231 HWND editor with the agg-go piano. Match all
          nine original captures and eight audio comparisons exactly.
          Verify outgoing MIDI and the blank view with embedded WAV on reopen.
    - [x] Port the 365 × 231 X11 layout with playable piano, editable
          UTF-8 path and the native chooser. Match eight audio blocks and
          match panel pixels outside entered path text. In native Linux
          REAPER, recall the embedded WAV after moving its source file.
    - [x] Add the 365 × 231-point Cocoa view with native path field and
          chooser. Match the piano and waveform in eight logical frames.
          Cross-link both Mac architectures and the AppKit fixture.
    - [ ] Compare native picker, text, HiDPI and audio behavior on Windows
          and macOS. Verify retained Win64 audio and AIFF and AU behavior.
  - [ ] Pascal Script editor parity.
    - [x] Capture the original editor hierarchy and verify load, compile,
          recall and parent-first teardown in the Linux editor.
    - [x] Compare thirty original frames from all five binaries. Verify
          the published and retained source raster groups, F9, diagnostic
          output, splitter travel and compiled audio after an error and
          editor reopen. Record the distinct visible source on reattach.
    - [x] Restore embedded syntax-colored editing and the output
          splitter on Linux X11. Replay typing, Copy, Paste, F9 and
          the original source on reattach. Verify unchanged compiled
          audio after a failure, all 90 audio cases and native REAPER recall.
    - [x] Add the 568 × 354-point Cocoa view with AppKit controls and
          the shared source document and glyphs. Match all six logical
          X11 source-pane rasters and cross-link both Mac architectures.
    - [x] Add the 568 × 354 HWND editor. Verify physical typing,
          clipboard, Load and Save, F9, splitter and source and state on
          reopen under Wine. Match all thirty compiler output panes.
    - [ ] Close the toolbar, font and scrollbar raster gaps and verify
          additional SynEdit commands. Run AppKit and replay compile
          errors and project recall in native Windows and macOS DAWs.
  - [ ] Barberpole Tuner editor parity.
    - [x] Reproduce the brushed backdrop with agg-go. Compare with the
          published Win32 release and verify 1× and 2× drawing on X11.
    - [x] Add HWND and match the idle and live phase panel captures under
          Wine. Verify all six selectors and routed input at 125% and 200%.
    - [x] Cross-link the Cocoa tuner with the shared AGG backdrop and phase
          history. Verify the Windows probe and the Linux REAPER state replay.
    - [x] Verify same-selector release and the final original click row
          in native REAPER on X11. Check both E glyphs and hit rectangles
          at up to 200%, detect parent-first destruction, and reopen the
          saved H project twice.
    - [ ] Match text and texture pixels, and run the native Windows and
          macOS DAW checks at matched scales.
  - [ ] VST Host Opcode Logger editor parity.
    - [x] Restore the distinct published and retained Win32 layouts. Verify
          1× and 2× geometry, log interaction, automation, export and reopen
          under Wine.
    - [x] Restore both edition layouts on X11 and Cocoa. Export the visible
          memo on all three platforms, including cleared and paused states.
          Reset Automatic Updates and the memo on attach as in the originals.
    - [x] Measure the retained Win64 scrollbar's 0.001 line and page
          steps and reproduce them on X11. Verify the right arrow, thumb
          drag and view reopen in native REAPER. Reopen both saved projects
          for audio rendering and compare their dated traces.
    - [x] Verify a stationary thumb click, Right, Home and End, and
          right-arrow repeat and release in native X11 REAPER. Reopen
          both projects for silent rendering and compare the six dated
          traces. Cross-link Win64 and both Cocoa modules.
    - [x] Match the original retained Win32 stationary thumb step from
          0.751 to 0.752. Retain the full trace in the memo and paused
          exports. Verify both X11 memo viewports with physical wheel,
          page and endpoint keys. Verify full memo export in Win64 Wine
          and cross-link both Cocoa modules and AppKit fixtures.
    - [x] Compare physical mouse and keyboard selection in the three
          Win32 forms. Verify drag, Shift+Right and Ctrl+C on both X11
          editions in native REAPER, including the copied CRLF.
    - [x] Match X11 forward tab order and each edition's physical
          Shift+Tab jump from Memo. Verify focus and Space activation
          in native REAPER and re-render both reopened sessions.
    - [x] Wrap X11 memo rows at the display font width and preserve the
          original copied bytes across wrap and reflow. Compare a long
          native original trace and repeat the Linux REAPER replay.
    - [x] Match the terminal line and 500 ms caret on X11. Verify both
          positions and blink frames in native REAPER, terminal CRLF
          on copy and both silent reopened renders.
    - [x] Match all measured X11 toolbar bevel and checked and unchecked
          checkbox pixels. Recompare the retained scrollbar and run the
          native Linux editor and saved-project checks.
    - [ ] Match caption and memo text, scrollbar edges and exact
          word-break positions on X11. The fresh retained Win64 VST2
          physical replay returned load error 998. Run native Windows
          and macOS DAW checks.
  - [ ] Sigma Delta editor parity.
    - [x] Redraw the published signal path using agg-go and verify the branch
          states, numeric and hover readouts, and editor gestures on X11 and
          HWND. Re-run the original audio comparisons and REAPER state replay.
    - [x] Cross-link the Cocoa editor for arm64 and amd64. Render the AGG
          diagram into a 2× backing buffer when AppKit reports Retina scale.
    - [x] Verify the four ordinary X11 hover readouts and clearing on
          pointer exit. Reopen all three Linux REAPER projects and match
          the original audio sample for sample.
    - [ ] Resolve logo permission, match text and display scaling, and run
          the Cocoa and HWND views in native DAWs.
  - [ ] Simple Sine Synth editor parity.
    - [x] Match both published 503 × 73 keyboards at rest, held and released
          on X11 and Win64 under Wine. Verify 2× drawing and playback in
          REAPER and Windows attach and reopen in REAPER under Wine.
    - [x] Add the Cocoa editor and cross-link both architectures. Match all
          pixels of the shared keyboard painter offscreen at 1× and 2×.
    - [x] Match both published keyboards pixel for pixel in five rest,
          hover, held and release states on X11 and in the Wine HWND fixture.
          Verify pointer exit, playback and view reopen in native Linux
          REAPER. Cross-link Cocoa with hover tracking on both architectures.
    - [x] Compare focused typing in both originals. Match the unchanged
          503 × 73 chord raster in Wine and native X11, keep mouse painting,
          and match the shared note 72 hold and first release. Cross-link
          both Cocoa modules and verify live input in native Linux REAPER.
    - [ ] Compare further mouse and typing combinations and the original
          duplicate Note Off. Verify AppKit rendering and native DAW input
          on Windows and macOS.
  - [ ] Third-Octave Analyser editor parity.
    - [x] Capture the published and both retained 342 × 234 originals. Reproduce
          the red and blue 32-band charts, radio and spin controls on X11.
          Verify both VST3 classes in Linux REAPER at 1× and 2×.
    - [x] Port both forms to HWND. Match the chart pixels in the tested
          original states and verify live meter updates, gestures and
          reopening at 1× and 2× under Wine.
    - [x] Add both Cocoa forms and cross-link the module and AppKit
          fixture on arm64 and amd64. Recheck all ten Windows captures
          after sharing the chart layout code.
    - [x] Match the native gain field's text position and all nine 1×
          frames from the three originals in Wine. Verify the text
          rectangle, input and reopen at 1× and 2× for both HWND classes.
    - [ ] Close X11 and Cocoa raster gaps, run the AppKit fixture and
          verify rendering and live meters in native Windows and macOS DAWs.
  - [ ] Compander editor parity.
    - [x] Verify the original 611 × 226 form with both modes, including the
          released mouse and reopen behavior. Redraw the compressor and
          expander plots in agg-go and cross-link the Cocoa editor.
    - [x] Apply the shared original form to X11 and HWND. Verify the
          original pointer behavior and matched states at 1×, and verify
          scaled input up to 2×.
    - [x] Match the X11 axes to HWND when Liberation Sans resolves for
          Arial. Reduce the mean readout and arrow RGB errors by at
          least 75% in eight original states. Verify the X11 core-font
          fallback, scaled pointer input and native REAPER replays.
    - [ ] Close the remaining chart raster, baked tick label and subpixel
          text differences. Run native Windows and macOS DAW checks.
  - [ ] StereoMeterVST editor parity.
    - [x] Port the published 200 × 220 HWND meter, its four context menu
          entries and live Blend trail. Check the traced point positions,
          scaling and reopening under Wine.
    - [x] Add the fixed Cocoa view with the shared agg-go plot, live
          Blend and four context menu entries. Cross-link the module and
          AppKit fixture on Intel and Apple Silicon. Verify ten retained
          HWND replay frames remain pixel-identical.
    - [x] Restore the published four-item X11 popup and the shared agg-go
          Blend trail. Verify all three submenus, the Blend check,
          Escape and anti-phase plotting in native REAPER. Reopen the
          saved project twice and render sample-exact audio. Verify that
          the popup follows the embedder's screen, releases both grabs on
          ancestor hide and handles resize after parent destruction.
    - [ ] Establish permission for the original photographic backdrop.
          Match native text and menu raster, keyboard invocation and
          HiDPI states. Run native Windows and macOS DAW checks.
  - [ ] BetaMeta editor parity.
    - [x] Identify Meta White and Meta Old in the published DLL. Verify the
          Windows meter at 1× and 2×, including mode, levels and reopening.
    - [x] Port the current 454 × 187 rail meter to Cocoa and cross-link
          the AppKit fixture on Intel and Apple silicon. Rerun the
          X11 meter and both REAPER state recalls with sample-exact
          audio. Cross-link the Windows module.
    - [ ] Resolve skin and lettering permission and match style switching.
          Run AppKit and verify HiDPI, Windows and Mac native DAW sessions.
  - [ ] TunaBUG editor parity.
    - [x] Verify the published tuning states. Match selected-string re-click
          behavior and cross-link the new Cocoa tuner on both architectures.
    - [ ] Resolve artwork and lettering permission, match the original scale
          and buttons, and verify in native Windows and macOS DAWs.

#### 7.8.4 Editors added during 7.8

- [ ] Bring the editors first ported during 7.8 up to parity, using the
      criteria in 7.8.3. Add the missing X11 and Cocoa views where only
      the Windows editor exists, by moving the editor onto `editorkit`
      rather than adding platform C.
  - [ ] Spin Bug Lite editor parity.
    - [x] Port the December 2009 317 × 190 HWND form with its procedural
          dial, selectors and background. Verify 17 paired states,
          both native menus, 2× input, saved state and reattachment.
    - [x] Port the 317 × 190 X11 editor using the shared input and
          agg-go dial. Match both HWND popups exactly, reproduce the
          host trace and verify 2× input and native REAPER recall.
    - [x] Add the 317 × 190-point Cocoa editor with the shared renderer
          and AppKit selectors. Cross-link its fixture and module for
          Intel and Apple Silicon. Recheck all 18 X11 and 18 HWND frames.
    - [ ] Match the original dial, menu and randomized texture raster.
          Verify the retained host-write and Win64 host panel behavior.
          Run AppKit and compare matched HiDPI and native DAW states.
  - [ ] Audio Amelioration editor parity.
    - [x] Port both 291 × 302 HWND forms with the original switches,
          sliders and spectrum plots. Match all 70 original captures,
          including live spectrum, bypass and reopening. Verify scaling,
          gesture reentry, and all 550 existing audio comparisons.
    - [x] Port both X11 forms. Match 30 HWND parameter traces and the
          spectrum and captions at 1× and 2×. Verify physical Exciter
          Amount edits and saved-project recall in native Linux REAPER.
    - [x] Add both 291 × 302-point Cocoa editors with the shared
          spectrum renderer. Cross-link both architectures and the
          AppKit fixture. Match the 30-frame Windows and X11 regressions.
    - [ ] Match remaining stock trackbar pixels and reconcile VST2
          detent or setup writeback with saved VST3 state. Run AppKit
          and compare matched HiDPI and native Windows and macOS DAWs.
  - [ ] [Parametri-Q Lite editor parity](../vst3go-plugins/plugins/eq/parametri-q-lite/testdata/reference/EDITORS.md)
    - [x] Capture 60 January and February Win32 frames. Verify the
          794 × 348 and 796 × 349 forms, the licensed five atlases and
          the headless Win64 edition.
    - [x] Port the January HWND using the original artwork, response
          cache, I/O dial behavior and peak meter. Verify 18 paired
          states, nine gestures, reentry, saved state and 249 audio cases.
    - [x] Port the January X11 view. Match nine gestures, graph centers,
          menu and meter regions. Recall Gain and Type edits after a
          fresh native REAPER process and recheck all 249 audio cases.
    - [x] Add the 794 × 348-point January Cocoa view with the shared
          response and AppKit Type menu. Cross-link both Mac architectures
          and its fixture. Recheck all 18 HWND and X11 pairs and 249 audio cases.
    - [ ] Match remaining caption and graph pixels and runtime grain.
          Resolve the distinct February selector and effect mapping.
          Run AppKit and verify native Windows and macOS DAWs and matched HiDPI.
  - [ ] Plate Reverb editor parity.
    - [x] Port the 454 × 120 HWND editor for all three classes. Compare 84
          client states against both published and both retained originals,
          including dial resets, native menus, scaling, reentry and state.
    - [x] Port all three X11 forms. Compare 84 original states and
          match all 63 corresponding HWND client frames exactly.
          Verify presets, Dry gestures, About and native REAPER recall.
    - [x] Add all three 454 × 120-point Cocoa forms with AppKit
          presets and About. Cross-link both architectures and the fixture.
          Verify 66 Windows and 66 X11 regression frames.
    - [ ] Match retained Win32 translucency, captions and borders and
          the X11 preset menu and About geometry. Run AppKit and verify
          matched HiDPI and native Windows and macOS DAWs.
  - [ ] Spectral Gate editor parity.
    - [x] Port the published 431 × 123 HWND editor with its original licensed
          dials and selector. Match all 18 captures, including the native
          popup and accelerators. Verify 2× input, saved state, focus and
          synchronous reattachment under Wine.
    - [x] Port X11 and match all 18 published panels and the Windows
          2× capture. Verify identical control traces and reopen both
          the Threshold drag and popup edit in native Linux REAPER.
          Verify that all 27 Noise Reduction regression frames match
          after sharing the native view and caption sampling code.
    - [x] Port the 431 × 123-point Cocoa view with native selector menu.
          Cross-link both architectures and the AppKit fixture. Verify
          all 46 combined Spectral Gate and Noise Reduction X11 frames.
    - [ ] Run AppKit and verify native Windows and macOS DAWs and original
          HiDPI. Compare the retained stitched-dial form and resolve
          original writeback at the two host-only FFT/window values.
  - [ ] Vocoder editor parity.
    - [x] Verify both identical published DLLs, port the three scrollbars
          and procedural piano to HWND, and match all 18 capture pairs.
          Verify keyboard audio, automation, state, release on detach and
          host reentry. Preserve the current input-only MIDI bus.
    - [x] Port the published editor to X11 and verify piano audio,
          scrollbar edits, state, focus and synchronous reattachment.
          Match 14 original panels exactly and verify a native Linux
          REAPER Input Volume edit after reopening. Recheck all 18 HWND
          captures and the Windows audio and lifecycle fixture.
    - [x] Port the published editor to Cocoa at 262 × 142 points.
          Cross-link both architectures and the AppKit fixture. Verify
          all eight X11 regression frames and cross-build Windows.
    - [ ] Match the 13 differing pixels in the focused X11 arrow-step
          thumb. Verify the retained forms and their higher keyboard
          octave. Expose and verify the original outgoing notes if the
          host bus contract is extended. Run the AppKit fixture and
          verify native Windows, macOS DAWs and original HiDPI rendering.
  - [ ] ConvoFX editor parity.
    - [x] Verify the byte-identical original archive and installer DLLs.
          Port the published 242 × 128 view with its licensed KnobMan
          atlas. Match all 16 captures and verify 2×, 40 IR slots,
          fractional dial movement, explicit damping and saved state.
    - [x] Port the published form to X11 and match all 16 original
          captures and the HWND 2× capture. Verify a Gain drag and
          project reopen in native Linux REAPER.
    - [x] Port the published view to Cocoa in fixed 242 × 128 points
          with backing-scale rendering. Cross-link both architectures
          and the AppKit fixture. Recheck HWND builds and X11 comparisons.
    - [ ] Resolve the retained editions that fault before the editor.
          Compare the original's opening damping write with the VST3
          factory state. Verify native Windows, AppKit and macOS DAWs
          and original HiDPI. Confirm impulse redistribution permission.
  - [ ] ConvoFXLite editor parity.
    - [x] Capture all three original DLLs and port the published
          242 × 128 Win32 view with its licensed KnobMan atlas. Match
          15 pairs at equivalent settings and verify 2×, fractional IR
          gestures, state restoration and callback reentry.
    - [x] Port the published form to X11 and match all 15 published
          comparisons and the HWND 2× capture. Verify a Gain drag
          and project reopen in native Linux REAPER.
    - [x] Port the published view to Cocoa in fixed 242 × 128 points
          with backing-scale rendering. Cross-link both architectures
          and the AppKit fixture. Recheck HWND builds and X11 comparisons.
    - [ ] Compare the different retained dials and startup values.
          Resolve retained Win64 automation and verify native Windows,
          AppKit, macOS DAWs and original HiDPI appearance.
          Confirm permission to redistribute the external impulse responses.
  - [ ] Quadropolis editor parity.
    - [x] Verify the distinct 137 × 137 2004 and 192 × 192 2010 forms.
          Port the 2010 shape to HWND and match both original captures.
          Verify 2×, fixed sizing and host destruction under Wine.
    - [x] Add the 2010 X11 and Cocoa views. Match both 1× originals
          and the verified Windows 2× raster on X11. Verify native
          Linux REAPER project reopen. Link both Cocoa architectures
          and the AppKit fixture.
    - [ ] Port the 2004 shape and right-click HRTF picker with support
          for alternate responses and path persistence. Reconcile this
          with the current external checksum-verified response contract.
          Verify native Windows and macOS, original HiDPI, and the
          retained editions.
  - [ ] Quadrophonics editor parity.
    - [x] Capture all six original 374 × 79 panels. Port the four VST3
          classes to HWND with the stock original colors and captions.
          Match eight captures and verify 2×, resize and reattachment.
    - [x] Add X11 and Cocoa to all four classes. Match all eight original
          X11 panel captures and four validated 2× Windows projections.
          Open all four views in native Linux REAPER and reopen the saved
          project. Link the Cocoa modules and fixture on both architectures.
    - [ ] Run the AppKit fixture and native Windows and macOS DAW checks.
          Compare original HiDPI appearance and confirm retained edition
          mapping.
  - [ ] 2-Oszillator Synth editor parity.
    - [x] Port the 498 × 189 published editor with its two ADSR graphs,
          native controls and procedural agg-go keyboard. Match all 28
          capture pairs and verify audio peaks, note events, saved state
          and reentry under Wine.
    - [x] Port the X11 form and match all 38 pairs, including every
          waveform popup selection. Verify 1.5× and 2×, audio, MIDI and
          state. Edit Output Level in native Linux REAPER and recall it
          in a new process. Recheck all 28 HWND pairs after sharing code.
    - [x] Add the 498 × 189-point Cocoa view. Cross-link Intel
          and Apple Silicon modules and the AppKit fixture. Recheck
          all 38 exact X11 comparisons and cross-build Windows.
    - [ ] Match original text editing, caret and scrollbar repeat.
          Resolve original above-range Osc1 Attack and Resonance DSP
          and recall. Run AppKit and verify native DAWs and original
          HiDPI rendering.
  - [ ] Simple Crosstalk Cancellation editor parity.
    - [x] Capture all three originals and port the published 665 × 281
          Windows form with the original licensed speakers, seven native
          scrollbars, Bypass and disabled AGC. Compare twelve paired
          states and verify state, programs and reentry under Wine.
    - [x] Port the 665 × 281 published form to X11. Match twelve HWND
          parameter traces and restore a physical Speaker Distance edit in
          native Linux REAPER. Recheck the HWND capture and 450 audio cases.
    - [x] Add the 665 × 281-point Cocoa view with the shared renderer
          and control model. Cross-link both architectures and its
          fixture. Recheck thirteen Windows and thirteen X11 regressions.
    - [ ] Match the retained custom sliders and remaining texture and
          control-edge pixels. Run AppKit and verify original HiDPI and
          native Windows and macOS DAWs.
  - [ ] Noise Reduction editor parity.
    - [x] Open all four published and retained originals. Port the
          published 348 × 147 Win32 form with the licensed artwork,
          five dials, two menus and profile capture LED. Match all 26
          published captures, and verify 2× input, saved state and
          reentry under Wine.
    - [x] Port the published X11 view and match all 26 original-size
          captures, including both menus, and the Windows 2× panel.
          Verify identical host traces and both popup edits after
          native Linux REAPER project reopen. Recheck the HWND replay.
    - [x] Port the 348 × 147-point Cocoa panel with AppKit menus and
          backing-scale rendering. Cross-link both architectures and the
          fixture. Verify all 27 X11 regression captures and host traces.
    - [ ] Resolve the distinct Win64 editor and the original's host
          writeback when visible limits clip saved controls. Run native
          AppKit and verify menus, HiDPI and native Win64 and macOS DAWs.
  - [ ] Barberpole Flanger editor parity.
    - [x] Capture four distinct original binaries. Port the published
          Win32 247 × 115 editor with the licensed dial atlas and exact
          native selector. Match all 20 paired states and verify 2× input,
          normalized edits, reentry and Windows REAPER project recall
          under Wine.
    - [x] Add X11 and match all 20 published captures, including the
          Algorithm popup. Verify scaled input and callback reentry.
          In native Linux REAPER, drag Mix and choose an Algorithm by key,
          then reopen a saved session and verify both values.
    - [x] Add the Cocoa view with the same panel and controls. Link both
          Mac architectures and the AppKit fixture. Recheck X11 captures
          and cross-build Windows after sharing the renderer.
    - [ ] Resolve the differences in the retained Win32 and original
          Win64 variants. Verify original HiDPI and popup hover, run the
          AppKit fixture, and verify native Windows and macOS hosts.
  - [ ] Amp Sim editor parity.
    - [x] Capture the distinct 2010 and 2011 editors and classify all
          nine originals, including the four host-panel builds. Port the
          October 2011 HWND form with licensed artwork and verify 88
          paired captures at its 282 × 128 Wine size, scaling and state.
    - [x] Port the October 2011 X11 form. Compare 88 original states at
          282 × 128. Recheck all 22 HWND baseline frames and 378 audio
          cases. In native Linux REAPER recall physical Drive, model and
          numeric edits after a fresh reopen.
    - [x] Add the 376 × 171-point October Cocoa view with a native
          model menu and numeric fields. Cross-link both Mac architectures
          and the AppKit fixture. Recheck 22 HWND and 23 X11 frames.
    - [ ] Map the distinct February 2010 GUI and verify the headless
          variants. Match remaining textures, borders, numeric editing
          and 376 × 171 scaling. Run AppKit and verify native DAWs.
  - [ ] Exciter editor parity.
    - [x] Capture eleven working original forms and port all three
          mapped 319 × 129 HWND views with the licensed dial artwork
          and agg-go panel. Verify 150 capture pairs and 342 audio
          comparisons. Preserve saved Order above 8 on legacy reopen.
    - [x] Port all three 319 × 129 X11 forms with the shared agg-go
          panel. Match 45 HWND frames and all control traces. Verify
          native Linux REAPER Shape edits and saved Order 12.5 after
          reopening and recheck all 342 audio cases.
    - [x] Add all three 319 × 129-point Cocoa forms with the original
          dial art and input models. Cross-link both architectures and
          the AppKit fixture. Match the prior 45-frame regressions on
          Windows and X11 and recheck all 342 audio cases.
    - [ ] Match textures, captions and panel edges. Resolve the December
          2012 Win32 fault and the unmapped August Win64 audio and gestures.
          Run AppKit and verify HiDPI and native Windows and macOS DAWs.
  - [ ] ITA Phaser editor parity.
    - [x] Identify the independently licensed source background crop.
          Port the 377 × 217 June 2005 HWND and match all 18 captures.
          Verify six scrollbars, passive attachment, the distinct UI
          and host mappings, state, scaling, callback reentry and all
          126 original audio comparisons.
    - [x] Port the X11 editor and verify the original size, keyboard,
          gestures and fresh REAPER project recall. Match three published
          1× panels and the full 754 × 434 HWND capture exactly.
    - [x] Add the Cocoa editor with shared scrollbar rendering and
          gestures. Cross-link the AppKit fixture and module on Intel
          and Apple Silicon. Recheck all 19 X11 and 37 HWND frames.
    - [ ] Match remaining X11 scrollbar focus and hover pixels. Find
          the exact Delphi editor units and verify AppKit, native
          Windows and macOS DAWs and original HiDPI behavior.
  - [ ] Advanced Clipper editor parity.
    - [x] Capture and port the 217 × 293 2011 and 217 × 234 2008 HWND
          forms with the licensed original dials. Compare 42 states,
          including live meters, Hard Clip, resize and reopen under Wine.
    - [x] Port both editions to X11. Compare 42 original states and
          verify the live meters, 2× input, focus loss and reentry.
          Verify physical Hard Clip editing and recall in native Linux REAPER.
    - [x] Add both fixed Cocoa forms with the shared agg-go renderer.
          Cross-link both architectures and the AppKit fixture. Verify
          the 42-frame HWND and X11 replays and all 432 audio cases.
    - [ ] Match texture, text and LED edges. Verify the original Win64
          form on native Windows after its Wine fault. Run AppKit and
          verify matching native HiDPI and DAW states.
  - [ ] 2-Band Distortion editor parity.
    - [x] Capture all twelve originals and port the modern and September
          2008 319 × 129 HWND editors using the licensed original dial
          atlas. Verify 105 capture pairs, gestures, state and REAPER recall
          under Wine. Keep the five original headless variants on host controls.
    - [x] Port both 319 × 129 X11 forms with licensed dials and captions.
          Compare 105 original states. Verify physical edits, hide, reopen
          and saved recall in native Linux REAPER. Match all 30 HWND
          regression frames and recheck all 522 audio cases.
    - [x] Add both 319 × 129-point Cocoa forms with shared licensed dials
          and native events. Cross-link both architectures and the fixture.
          Match 32 X11 and 30 HWND frames and recheck all 522 audio cases.
    - [ ] Close texture, font and dial-edge raster differences. Run AppKit
          and compare matched HiDPI states in native Windows and macOS DAWs.
  - [ ] Linear Phase Butterworth editor parity.
    - [x] Capture both 182 × 133 release forms and port the November 2009 HP
          and LP HWND editors with the authorized original dial artwork.
          Match all 32 client captures. Verify gestures, scaling, saved state,
          focus cancellation and synchronous removal and reattachment.
    - [x] Port both X11 forms with the licensed Wine glyph masks. Match all
          32 captures at 1× and verify 2× input, attachment and saved pointer
          edits in native Linux REAPER.
    - [x] Port both Cocoa forms with the shared renderer and cross-link
          the module and AppKit fixture on arm64 and x86-64.
    - [ ] Run the AppKit fixture and verify native HiDPI label raster and
          DAW behavior. Establish the relationship to the retained Linear
          Phase from IIR Filter project.
  - [ ] Granular Pitch Shifter editor parity.
    - [x] Capture all three original 277 × 93 forms. Port the published
          January 2010 HWND design using the original dial strip and match
          all 17 captures. Verify pointer edits, factory alias display,
          scale, saved state and synchronous removal and reattachment.
    - [x] Port the published X11 form with exact licensed captions. Match
          all 17 original captures and verify scale, focus, reentry, and
          saved pointer edits in native Linux REAPER.
    - [x] Port the published 277 × 93 point Cocoa view using the shared
          renderer and controls. Cross-link the module and 17-state
          AppKit fixture for arm64 and x86-64.
    - [ ] Reconcile the original grain write on attachment with VST3
          saved-state preservation. Verify the retained 200 px travel,
          wheel and reset behavior. Run the AppKit fixture and compare
          HiDPI captures and native Windows and macOS DAW behavior.
  - [ ] SoundTouch based Pitch Shifter editor parity.
    - [x] Capture the three Win32 editors. Port the 129 × 128 published 2010
          form to X11 on Linux amd64 with `soundtouch141`. Match every opaque
          dial pixel across 15 captures. Verify input, same-value host writes,
          state recall, 200% sizing and native Linux REAPER pointer edits.
    - [x] Verify the opt-in Win64 engine against Linux across 24 exact
          traces and against 264 original renders. Port the HWND editor.
          All 15 opaque dial comparisons match. Win64 REAPER under Wine
          recalls 4.65 semitones and accepts a second drag to 7.05.
          Verify a native focus transfer releases capture and ends the
          active edit through the HWND cancellation path.
    - [x] Cross-link the Intel macOS engine, registered Cocoa module
          and AppKit fixture. Recheck all X11 dial states and input.
    - [x] Translate the pinned stereo SSE path with SIMDe. Match all 24
          traces and written frame counts byte for byte under ARM64
          Linux emulation and measure zero callback allocations in 40
          cases. Verify the loader accepts compatible stereo and
          rejects scalar stereo. Replay all 264 stereo references and
          288 Split cases under ARM64 Linux emulation. Cross-link the
          Apple silicon engine, VST3 module and AppKit fixture.
    - [ ] Match captions and randomized backgrounds. Run native
          Windows and macOS DAWs and compare matched HiDPI states.
          Resolve the 2009 DSP and retained editions.
  - [ ] Split Harmonizer editor parity.
    - [x] Capture 46 states from the 325 × 267 and 414 × 267 editions.
          Port both tagged X11 views with the exact licensed dial atlas,
          paired controls, encoding, and the 2010 attachment writes.
          Verify 2× gestures, callback reentry and native REAPER recall.
    - [x] Port both opt-in editors to HWND. Compare all 46 original-size
          states, match X11 gesture traces and verify 2× scaling.
          Win64 REAPER under Wine recalls .500166655 Detune and accepts
          a second drag to .500333309 for each class.
    - [x] Port both views to Cocoa using the shared renderer and
          Option pairing. Cross-link both architectures, their matching
          engines and the AppKit fixtures. Verify 46 states on each of
          X11 and HWND with identical gesture traces.
    - [x] Verify 12 scalar mono traces are sample-identical to SSE.
          The Apple silicon engine preserves all 216 settled Split
          comparisons across 288 runs and allocates zero in 40 callback
          probes on scalar Linux. Verify the final ARM engine and classes
          cross-link.
    - [x] Balance edits before clamping a replacement attachment.
          Verify reentry from the same parameter's BeginEdit and from
          the first EndEdit in a linked pair. Match the earlier traces
          for all 46 HWND and X11 states and replay all 288 audio cases.
    - [ ] Run AppKit and native DAWs at matched HiDPI. Close caption,
          panel-edge and randomized background gaps. Resolve the
          retained load faults.
  - [ ] Freeverb editor parity.
    - [x] Port the published 2009 and October 2008 ZIP 353 × 120 HWND forms
          using the authorized original dial artwork. Match dials, captions
          and toolbar buttons across all 38 comparisons. Verify preset
          controls, About, state, scaling and synchronous reattachment.
    - [x] Port both release forms to X11 and match all 38 HWND panel
          captures. Verify both preset popups and saved Dry edits in
          native Linux REAPER. Recheck the Windows and audio fixtures.
    - [x] Port both forms to Cocoa with native preset menus and About
          dialog. Link both architectures and the AppKit fixture. Verify
          all 40 X11 regression frames and the Windows cross-build.
    - [ ] Match remaining preset border and arrow pixels and compare the
          popup and About geometry. Resolve the retained Win32 GUI and
          Win64 load failures. Verify native AppKit, HiDPI and DAWs.
  - [ ] MoogVST editor parity.
    - [x] Port the published 297 × 79 HWND form with three stock scrollbars.
          Match all 11 captures. Verify full-width thumb tracking, keyboard,
          125% and 200% input, resize refusal and synchronous reattachment.
    - [x] Port all three scrollbars to X11. Match five of eleven comparison
          states pixel for pixel and verify saved pointer edits in native
          Linux REAPER. Test direct keyboard callbacks and scaled input.
    - [x] Port the shared scrollbar renderer and controls to Cocoa and
          cross-link the module and AppKit fixture for arm64 and x86-64.
          Verify all 13 X11 captures are unchanged, including scaled output.
    - [ ] Match transient scrollbar focus and hover pixels and verify
          physical keyboard routing in Linux DAWs. Compare original
          attach-time frequency and resonance writes with VST3 state
          preservation. Resolve the retained `NoEf` discrepancy. Run the
          AppKit fixture and verify native Windows and macOS DAWs at HiDPI.
  - [ ] Simple Sample Delay editor parity.
    - [x] Capture the 301 × 195 x86 edition and port its four scrollbars,
          value labels and inversion checkbox from the Delphi form. Expose
          the x64 host-panel edition separately and retain the working delay
          processor and state compatibility.
    - [x] Compare default and automated 1× client screenshots on Linux and
          Windows under Wine. Verify the two editions in REAPER on Linux
          at 1× and 2× and run the Win64 HWND probe.
    - [x] Match the original form on startup and reopen. Restore feedback,
          dry, wet and inversion visuals on their observed parameter writes.
          Compare all three states in Linux REAPER and HWND under Wine.
    - [ ] Close the typography and stock rendering
          differences recorded in the [capture notes](../vst3go-plugins/plugins/delay/simple-sample-delay/testdata/reference/CAPTURE.md#editor-comparison).
          Verify both editions in native Windows and macOS DAWs.
  - [ ] Tiny-Q editor parity.
    - [x] Verify the 131 × 35 June release and 131 × 33 September builds.
          Port the June X11 editor, band controls, response and stereo meter.
    - [x] Port the June editor to HWND and verify pointer gestures, response
          and stereo meter, reattachment and 125% and 200% under Wine.
    - [x] Port the June editor to Cocoa. Cross-link both architectures
          and the AppKit host fixture with the shared renderer.
    - [ ] Match the September layouts, context menus, snapshots and Alt
          gestures, close the June raster differences and verify Windows
          and macOS DAWs.
  - [ ] Simple Gate editor parity.
    - [x] Verify and port both published 252 × 46 GUI editions on Windows.
          Match the 2008 startup display and preserve the separate x64 host
          panel. Verify mouse, keyboard and 2× reopening under Wine.
    - [x] Port both forms to Linux and macOS. Verify the native X11 editors
          and host panel in REAPER, and cross-link both macOS architectures.
    - [ ] Close Linux and macOS stock-control raster and text differences.
          Verify both editions in native Windows and macOS DAWs.
  - [ ] Simple Limiter editor parity.
    - [x] Capture both original forms. Port the retained 252 × 126 scrollbars
          and attachment rounding to HWND. Verify pointer, keyboard, automation
          and 2× sizing under Wine.
    - [x] Port the retained form to X11. Compare startup, automation,
          gestures and reopen with the original, including 125% and 200%.
    - [x] Add Cocoa with the shared scrollbar interaction. Cross-link
          the bundle and AppKit fixture for both Mac architectures.
    - [ ] Close the font and scrollbar raster differences and run native
          DAW and Retina checks.
    - [x] Match the published bitmap byte for byte to the licensed Delphi
          source and its procedural KnobMan artwork.
    - [x] Port the published 272 × 88 HWND form with the licensed original
          artwork. Match all 12 frames under Wine, including both endpoints,
          live dial movement and reopened values. Verify 2× sizing and
          synchronous removal and reattachment.
    - [x] Port the published four-dial edition to X11 with the shared
          agg-go panel and pointer controls. Match all pixels outside the
          text rows in seven original comparisons and verify 200% input,
          automation, reopen and reentry during host edit callbacks.
          Verify pointer edits and saved-project recall in Linux REAPER.
    - [x] Add Cocoa for the published four-dial edition at 272 × 88 points
          with backing-resolution rendering. Cross-link the module and
          two-edition AppKit host for arm64 and x86-64.
    - [ ] Match the published X11 title and caption raster. Run the native
          AppKit fixture and DAW checks, and compare matched HiDPI states.
  - [ ] Simple Compressor editor parity.
    - [x] Capture the Windows January 2010 and September 2008 forms and
          confirm the published 2011 x64 host-panel edition. Port the 2010
          252 × 160 view to HWND and check input up to 2× under Wine.
          Verify native input and saved-project recall in Win64 REAPER under Wine.
    - [x] Capture the 2010 Win32 and retained Win64 Release callback order
          on open, host writes from both thumb positions, End and reopening.
    - [x] Match the 2010 Release overflow, thumb, caption timing, and bounded
          host normalization. Match all client pixels in four 1× states and
          verify the overflow thumb on saved-project recall in Win64 REAPER
          under Wine.
    - [x] Capture the same Threshold, Ratio, Attack and Release writes
          on opening between detents in both DLLs. Match callback order,
          thumb position and host readback in the 2010 Windows VST3.
    - [x] Compare the Release audio after opening, a thumb change, repeated
          automation, and reopening across seven fresh original processes
          per DLL. Verify the port's response after the first and repeated
          host writes from End.
    - [ ] Compare subsequent host writes across Threshold, Ratio, and
          Attack detents while the original and VST3 editors are open.
          Verify the resulting audio and callback behavior.
    - [x] Verify the retained Win64 GUI and stable audio against 2010
          Win32. Compare the compiled form, four states and 72 audio renders.
    - [ ] Confirm the retained Win64 GUI release provenance and the 2008
          and 2011 audio baselines. Port the 2008 form and preserve the
          2011 host panel when the matching classes are ready.
    - [x] Port the January 2010 form to X11 with the shared captions,
          attachment writes and Release state. Replay input and compare
          1× captures, check up to 200% input and verify project recall
          in Linux REAPER.
    - [x] Add the January 2010 Cocoa form and cross-link the AppKit host
          fixture for arm64 and x86_64.
    - [ ] Match X11 text and scrollbar raster, pressed states and hold
          behavior. Verify matched-scale rendering, input and recall in
          native DAWs. Extend X11 and Cocoa to the 2008 edition when its
          audio baseline and class are ready.
  - [ ] Simple Feedback Compressor editor parity.
    - [x] Open the 2010 Win32 archive and installer, September 2008 ZIP,
          and retained Win64 forms. Port the 2010 344 × 150 form to HWND
          using the original RG dial artwork. Verify the drag, modifier,
          Attack floor, automation, state and 2× input in Wine.
    - [x] Port the 344 × 150 January form to X11 and compare 13 HWND
          states. Verify scaling and fresh native Linux REAPER recall of
          a physical Threshold edit. Match all 36 pre-port audio renders.
    - [x] Add the 344 × 150-point Cocoa view with the shared painter.
          Cross-link both architectures and its AppKit fixture. Verify
          14 X11, 13 HWND and 36 audio regressions.
    - [ ] Close panel and readout pixel gaps. Verify nested automation,
          the current original audio replay discrepancy and the 2008 and
          retained Win64 form and audio differences. Run AppKit and
          compare HiDPI and native Windows and macOS DAW sessions.
  - [ ] Oversampled Tanh editor parity.
    - [x] Open all three 299 × 36 references and port the published and
          retained forms to HWND. Match every pixel in five 1× states and
          verify typed input, thumb drags and reattachment at 2×. Verify
          both classes in Win64 REAPER under Wine through saved-project recall.
    - [x] Port both classes to X11 and check text entry, dropdown, slider
          and scaling up to 2×. Verify slider input and saved state in
          Linux REAPER, including the transition write on attachment.
    - [x] Verify dropdown input and saved-project recall in Linux REAPER
          after fixing native focus handoff. Cross-link both Cocoa editors
          and the AppKit fixture for Intel and Apple Silicon.
    - [ ] Close X11 font and dropdown raster gaps and verify direct typing
          in Linux DAWs. Run AppKit, native Windows and macOS DAW checks
          with matched HiDPI states.
  - [ ] Dither & Noiseshaper editor parity.
    - [x] Capture all five originals. Port the published and retained
          241 × 56 IIR forms and the working 251 × 85 FIR form to HWND.
          Match 12 screenshots and verify 2× input and reopening under Wine.
    - [x] Port all three working forms to X11 with the shared parameter
          model and agg-go panel. Verify typing, menus, spinner, clipped
          IIR Frequency, dial gestures and reattachment through 2×.
          Native Linux REAPER recalls physical 17-bit depth from each
          saved class and accepts a second edit to 18 bits.
    - [x] Rebuild the shared HWND parameter model and compare all 12
          original frames pixel for pixel under Wine. Compare 12 X11
          frames at 1× and three scaled HWND states. At 1× locally
          available Tahoma leaves 6.84–8.52 mean RGB levels of error.
    - [x] Fix the HWND dial hit area. Physical Amplitude drags from
          1 to 1.44 save and recall in all three Win64 REAPER instances
          under Wine. All 12 original RGB frames and three archived
          2× HWND frames still match pixel for pixel.
    - [x] Recheck all 552 original audio cases. The retained Win64
          Lazarus FIR keeps three check wrappers through open and start.
          Each rejects its own callback address and returns before DSP.
          The retained Win64 IIR installs working callbacks on open.
    - [x] Port the three working forms to Cocoa. Cross-link both
          architectures and the AppKit fixture. Compare all 15 X11
          frames byte for byte and repeat native REAPER depth recall.
    - [x] Match sampled Win32 depth copy, cut, paste and
          invalid text behavior on X11. Verify all three classes can
          retry when a clipboard owner disconnects. The same-font
          comparison preserves all 15 sampled RGB frames.
    - [x] Match the native HWND depth clipboard and the original
          decimal and signed hexadecimal parsing. Preserve the
          measured HWND captures at 96 DPI and 2×. Cross-link the
          Cocoa depth clipboard fixture for both architectures.
    - [x] Keep the depth text and parameter in sync when a host moves
          focus during paste. Verify blur and refocus in all three HWND
          and X11 classes with the previous raster comparisons intact.
    - [ ] Close stock control, text, dial and dropdown raster gaps.
          Verify Cocoa depth clipboard behavior and X11 clipboard
          retention across close without a manager. Run AppKit and
          matched HiDPI checks in native DAWs. Locate an audible
          Lazarus FIR build or reproduce its source with working
          callback registration before adding its distinct spinner.
  - [ ] Flanger editor parity.
    - [x] Verify the 195 × 89 October and January forms. Port both to
          HWND with the original dial strip and their distinct gestures.
          Verify the three audible headless originals use the host panel.
    - [x] Port both 195 × 89 X11 forms. Match all 16 HWND frames and
          recheck 774 audio cases. Recall both physical Depth edits in
          fresh native Linux REAPER processes.
    - [x] Add both 195 × 89-point Cocoa forms with the same licensed
          atlas and gesture models. Cross-link both architectures and its
          fixture. Recheck the 16 prior frames on both HWND and X11.
    - [ ] Close the one-level RGB rounding difference and verify early
          headless Win64 audio. Run AppKit and compare HiDPI states and
          native Windows and macOS DAW recall.
  - [ ] Simple Chorus editor parity.
    - [x] Capture the 2009 and August 2011 306 × 89 editors and verify
          both HWND ports with the licensed original dial artwork.
          Check 48 matched states, gestures, preset reopen, state restore
          and 125% input under Wine. Keep the independently captured
          Generic edition on the host panel.
    - [ ] Match the August 2011 Depth reset below the declared minimum,
          the x64 Speed readout and the remaining one-level raster
          difference. Establish the appropriate release mappings.
    - [x] Port both 306 × 89 X11 forms. Match all 26 HWND frames and verify
          48 original comparisons, 342 audio cases and physical Depth
          edits and fresh recall for both forms in native REAPER.
    - [x] Add both 306 × 89-point Cocoa forms. Cross-link both Mac
          architectures and the fixture. Match 28 X11 frames, 26 HWND
          frames and all 342 prior audio renders on each platform.
    - [ ] Run AppKit and verify HiDPI captures and saved-project recall
          in native Windows and macOS DAWs.
  - [ ] Hum Removal editor parity.
    - [x] Capture the 2009 custom, 2011 headless and 2012 installer
          editions. Port the 396 × 350 installer editor with agg-go
          and the original dial strip. Verify 20 states, selector and
          capture input, reattachment and 200% sizing under Wine. Verify
          saved cutoff and capture state in Windows REAPER under Wine.
    - [ ] Match the original graph refresh timing, capture LED on reopen,
          text and chart raster. Resolve the distinct 2009 form and
          2011 headless audio mapping.
    - [x] Port the installer form to X11. Match 21 HWND states,
          including 2×. Verify physical Frequency and Capture edits,
          restored LED state in native REAPER and all 187 audio cases.
    - [x] Add the 396 × 350-point Cocoa installer form with a native
          high-pass menu. Cross-link both architectures and the fixture.
          Match 21 X11 and HWND state regressions and recheck 187 audio cases.
    - [ ] Run AppKit and verify matched HiDPI, gestures and saved recall
          in native Windows and macOS DAWs.
  - [ ] Decimator editor parity.
    - [x] Match the 244 × 230 Windows panel with agg-go and the original
          bitmaps. Compare all 23 1× states pixel for pixel, including all
          six drags, both filters, About and reopen. Verify 200% sizing
          and host callback teardown under Wine. Verify pointer edits and
          saved-project reopen in Windows REAPER under Wine.
    - [x] Port the X11 view with the shared renderer. Verify 23 paired
          captures with identical artwork and native REAPER pointer edits
          and saved-project recall on Linux.
    - [x] Port the Cocoa surface at 244 × 230 points with backing-resolution
          graphics. Cross-link the VST3 and AppKit fixture on arm64 and amd64.
    - [ ] Match X11 typography. Run the AppKit fixture, compare matched
          HiDPI states and verify native Windows and macOS DAW behavior.
  - [ ] Variable Delay editor parity.
    - [x] Capture seven Windows references and port the 301 × 146 form to
          HWND. Verify all three scrollbars, 150% input, state recall and
          reentrant host callbacks. Match all 42 frames under Wine, including
          the initial mix readouts after reopen and the update on the next
          write. Verify the four headless references use the DAW panel.
    - [x] Port the 301 × 146 form to X11 and verify keyboard input, scrollbar
          tracking, 2× sizing and host callbacks. Verify pointer edits and
          saved-project recall in native Linux REAPER.
    - [x] Port the 301 × 146-point Cocoa editor with the shared scrollbars.
          Cross-link the VST3 and AppKit fixture on arm64 and x86-64 and
          reproduce all 14 prior X11 fixture images byte for byte.
    - [ ] Match X11 caption, arrow and focus rendering. Run the native Cocoa
          fixture, verify the archived macOS host-panel build and compare
          matched HiDPI states and native Windows and macOS DAW behavior.
  - [ ] Party-Delay editor parity.
    - [x] Port the published 222 × 358 editor to HWND using native controls
          and an agg-go frequency-shift dial. Compare 12 original frames,
          including all four tabs, the filter menu, editor gestures,
          automation and program recall. Verify 150% input and same-view
          reattachment from a host edit callback.
    - [x] Port the published X11 form and all four tabs, including the
          filter list and agg-go dial. Compare 12 original states and
          reproduce 15 HWND frames byte for byte. Restore seven changed
          controls in a fresh native REAPER session.
    - [x] Port the published 222 × 358 form to Cocoa and cross-link the
          AppKit fixture for Intel and Apple silicon. Match 15 prior X11
          frames byte for byte, verify native REAPER recall and check all
          186 original audio cases on Linux. Compare the rebuilt Windows
          PE to the Wine-tested baseline after excluding its build ID and
          PE checksum.
    - [ ] Match the remaining dial, focus and status pixels. Resolve
          Invert and passive parameter writes against saved-state
          compatibility. Verify the retained Win32 and Win64 editor
          references, which raise exceptions under Wine. Run the AppKit
          fixture and native Windows and macOS DAWs at matched scales.
          Section 7.7 tracks the existing macOS arm64 DSP failure.
  - [ ] Degrading Delay editor parity.
    - [x] Match all 15 states of the 201 × 99 HWND editor with the
          original dials and agg-go, including gestures, checkbox and reopen.
          Verify the envelope mode's audio and HWND teardown under Wine.
    - [x] Port the 201 × 99 X11 form with the shared renderer, dial
          recentering and original checkbox audio behavior. Match all 15
          states pixel for pixel, including the captions. Verify 200% input,
          reattachment, native Linux REAPER pointer edits and saved recall.
    - [x] Add the 201 × 99 point AppKit editor with the original artwork,
          backing-resolution agg-go rendering, cursor recentering and checkbox
          mode. Cross-link the module and AppKit fixture for arm64 and amd64.
    - [ ] Run the native AppKit fixture and compare its full raster with the
          original, including captions. Verify physical cursor movement,
          matched HiDPI captures, checkbox behavior and recall in native
          Windows and macOS DAWs.
  - [ ] Chebyshev Waveshaper editor parity.
    - [x] Port the 344 × 296 editor for both published Win32 releases and
          the retained Win32 and Win64 forms. Use the original 24-dial strip
          and agg-go. Compare 100 screenshot pairs with 52 pixel-exact
          retained frames. Verify reset, wheel, 150% sizing and reentrant
          host callbacks.
    - [ ] Match the published Win32 caption and opaque dial raster.
          Resolve the 2011 Win64 custom editor and the headless edition
          mappings after verifying their audio and lifecycle.
    - [x] Add the four X11 editors. Match 50 HWND frames byte for byte
          and all retained original captures. Verify physical dial edits
          and recall in native REAPER, plus all 1,464 VST3 audio renders.
    - [x] Add all four Cocoa views and cross-link the AppKit ABI fixture
          for Intel and Apple silicon. Verify unchanged X11 frames and
          audio. Compare the rebuilt Windows module with the Wine-tested
          baseline after excluding the build ID and PE checksum.
    - [ ] Run the AppKit fixture and verify matched HiDPI states and native
          Windows and macOS DAWs.
  - [ ] Enhanced Gate editor parity.
    - [x] Port the distinct 340 × 305 published Win32 and retained Win64
          forms to HWND with agg-go. Match all nine dial crops in 20
          states per edition. Verify each gesture, retained Range editing
          beyond the host endpoint, scaling, pre-attachment meter history
          and reentrant host callbacks.
    - [ ] Match text, outlines, brush texture and checkbox initialization on
          reopen. Compare the published Range reset on attachment with the
          VST3's saved-gain behavior.
    - [x] Add both X11 forms and match all nine dial crops in 40 original
          states. Verify 114 audio cases bit for bit and restore physical
          Range edits in fresh native REAPER sessions.
    - [x] Add both Cocoa panels with the original dial strips and the
          native Source menu. Cross-link the AppKit fixture for Intel and
          Apple silicon. Match 40 prior X11 and 40 HWND states and all
          114 original audio cases.
    - [ ] Match X11 fonts and stock controls. Run the AppKit fixture and
          verify matched HiDPI states and native Windows and macOS DAWs.
  - [ ] ChunkDemo editor parity.
    - [x] Port the 285 × 123 form for the published and retained Windows
          classes using agg-go and the original dials. Verify distinct
          reset and wheel gestures, 2× input and saved chunk recall.
          Match all 14 published Win32 and retained Win64 frames exactly.
    - [x] Add both X11 views. Match the 14 HWND states per class outside
          four Symbol captions. Verify 2× input, reattachment and physical
          edits and Preset 2 in fresh native REAPER sessions. Run the 198
          original audio cases.
    - [x] Add both Cocoa views and cross-link both AppKit fixtures.
          Verify 32 unchanged X11 frames, physical REAPER recall and
          198 original audio cases. Compare the rebuilt Windows module
          with its Wine-tested baseline after excluding build metadata.
    - [ ] Match the Symbol captions and resolve the retained Win32 blend
          using a 32-bit VST3. Verify matched HiDPI states and native
          Windows and macOS DAWs.
  - [ ] Bass Baron editor parity.
    - [x] Port the original 476 × 413 form to Windows using agg-go and
          the licensed artwork. Compare 72 frames from four releases
          and verify fine gestures, both selector menus, host automation,
          project state, 125% and 200% sizing and reentrant callbacks.
    - [x] Add the X11 form with both selector families. Verify keyboard
          and pointer input, scaled gestures and reattachment. Restore
          the physical Frequency and split-menu edits in native REAPER.
    - [x] Add the Cocoa form and both native selector menus. Cross-link
          the AppKit fixture for Intel and Apple silicon. Verify 24
          unchanged X11 frames and native REAPER recall. Compare the
          rebuilt Windows module with its Wine-tested baseline after
          excluding the build ID and PE checksum.
    - [ ] Match the text, title glow, edges and background raster.
          Resolve the reopen clamp and local overflow positions for
          Response, levels and algorithms. Compare matched original font
          and HiDPI states and verify native DAWs.
  - [ ] Bass Extender editor parity.
    - [x] Port the 543 × 287 ten-dial form to HWND with agg-go. Verify
          all ten drags, Shift, wheel, host writes, program recall and 2×
          sizing. Compare eight states with the published Win32 original.
    - [x] Add the published X11 form and match all ten dial crops in
          eight HWND states. Verify clamp and fine gestures, 2× input and
          physical edits to all ten dials with recall in native REAPER.
    - [x] Add the Cocoa form and cross-link the AppKit fixture for both
          Mac architectures. Verify nine unchanged X11 states, including
          2×, the verified HWND dial crops and 120 original audio cases.
    - [ ] Match the text and verify original clamp and attach writebacks.
          Resolve retained Win32 frequency reset and the published and
          retained Win64 editor openings. Verify matched HiDPI states and
          native Windows and macOS DAWs.
  - [ ] SubBoost editor parity.
    - [x] Port the published 339 × 229 Windows form with agg-go and the
          original dials. Compare 40 frames and verify original gestures,
          the ignored wheel, popup selection, state recall, 125% and
          200% resizing and host reentry.
    - [x] Add the published X11 form and compare 21 states with
          HWND. Verify the ignored wheel, selector, scaled gestures,
          reattachment and fresh-process Level and Divide recall in native
          REAPER. Match six fresh Windows frames to their prior captures.
    - [x] Add the published Cocoa form and native Type menu. Cross-link
          the AppKit fixture on both architectures. Verify 24 unchanged
          X11 frames and repeat native REAPER recall. Compare the rebuilt
          Windows module after excluding its build ID and PE checksum.
    - [ ] Match backdrop, edges and labels. Reconcile the original
          Threshold and Release attachment writes, stale automation
          display and fractional Order with existing VST3 sessions.
          Resolve the retained Win32 editor exception and Win64 load
          failure. Verify matched HiDPI states and native Windows and
          macOS DAWs.
  - [ ] Hard Knee Compressor editor parity.
    - [x] Port the two 272 × 88 HWND editors using the original dial
          strips. Match all 14 published frames and all retained dial crops.
          Verify gestures, reentrant callbacks, 125% and 200% input, the
          Attack setting on attach and retained Threshold behavior on recall.
    - [x] Port both editions to X11 with the shared dial and gesture code.
          Match pixels outside text in 28 paired captures. Verify pointer
          edits and saved-project recall in native Linux REAPER.
    - [x] Port both 272 × 88 Cocoa forms and cross-link the two-edition
          AppKit fixture on arm64 and x86-64.
    - [ ] Match the retained Windows caption shadows and X11 text, run
          the native AppKit fixture, and verify matched HiDPI rendering
          and native Windows and macOS DAW attachment and recall.
  - [ ] Lightweight Dynamics editor parity.
    - [x] Port the 473 × 422 published HWND form with its original licensed
          dial strip and agg-go plot. Match all 15 dial faces in 35 states
          and verify 38 normalized gestures, scaling, saved state, reentry
          and native editor project recall in Windows REAPER under Wine.
    - [x] Add the published X11 form. Match all 15 dial faces in 35
          states and verify 38 edit callbacks, 2× input and 48 original
          audio cases. Restore Threshold, Soft Clip and host Mix in
          fresh native REAPER.
    - [x] Add the published Cocoa editor and cross-link the AppKit
          fixture for Intel and Apple silicon. Reproduce all 38 X11
          captures byte for byte and pass 48 original audio cases.
          Cross-build Windows and check the existing Wine capture bank.
    - [ ] Match the group, LED, figure labels and characteristic plot.
          Resolve the retained VSTPack 1.5 developmental form and its
          pointer behavior. Run AppKit and verify matched HiDPI states
          and native Windows and macOS DAWs.
  - [ ] Lightweight Feedback Compressor editor parity.
    - [x] Port all three 329 × 178 HWND editions with the original artwork
          and agg-go. Verify captions, dials and backgrounds in 90 paired
          captures and test the second Auto Gain gesture, saved-state
          recall, 125% and 200% sizing and synchronous reattachment.
    - [x] Add the three X11 views. Match 90 HWND states outside text and
          reproduce 99 fresh Windows frames byte for byte. Verify 486
          audio checksums and native REAPER dial, switch and preset recall.
    - [x] Add the three Cocoa forms and cross-link the AppKit fixture
          for both Mac architectures. Reproduce all 99 X11 frames and
          486 audio renders. Verify REAPER recall and compare the
          Windows build after excluding its build ID and PE checksum.
    - [ ] Match caption, graph and LED pixels and review original
          attach-time clamping against existing VST3 session values.
          Resolve the retained Win64 load failure. Run AppKit and verify
          matched HiDPI states and native Windows and macOS DAWs.
  - [ ] Lightweight Feedback Limiter editor parity.
    - [x] Port the shared 326 × 178 Windows form with its licensed dial
          strip and agg-go transfer graph. Match the dials, text and
          idle and live meter in 48 paired frames. Verify Auto Gain lock,
          automation, saved recall, 125% and 200% scaling and host reentry.
    - [x] Add the X11 editor and match all 24 HWND states at 1×.
          Compare all 48 original pairs and verify the Auto Gain lock.
          Restore manual Make Up and enabled Auto Gain in native REAPER.
          Verify 252 original audio cases and four live timing cases.
    - [x] Add the Cocoa view and cross-link its AppKit fixture on both
          Mac architectures. Replay 27 unchanged X11 states, native
          REAPER recall and 252 original audio cases. Compare the
          rebuilt Windows module after excluding its build ID and checksum.
    - [ ] Match graph and LED edge pixels, run AppKit and verify
          matched HiDPI states and native Windows and macOS DAWs.
  - [ ] Lightweight Multiband Compressor editor parity.
    - [x] Port the three 601 × 461 HWND forms using the original licensed
          dial strip and four agg-go plots. Compare 147 frames. Verify all
          27 dials, five switches, scaling, recall and reentry. Compare 32
          Auto Gain audio traces, including live curve and makeup edits.
    - [x] Add all three X11 forms. Match 147 HWND states outside captions
          and verify all 27 dials, Auto Gain writeback and 344 audio cases.
          Restore Threshold and Soft Clip in fresh native REAPER sessions.
    - [x] Add all three Cocoa forms and cross-link the AppKit fixture
          on both Mac architectures. Reproduce 153 X11 captures, native
          REAPER recall and 344 audio cases. Cross-link the Windows module.
    - [ ] Match plot strokes, LED falloff, captions and corners. Revisit
          the older crossover readouts and Auto Gain disable writeback
          against saved-state compatibility. Run AppKit and rerun the fresh
          Windows probe and verify matched HiDPI and native DAWs.
  - [ ] Lightweight Soft Knee Compressor editor parity.
    - [x] Port all three 329 × 178 HWND editions with the original dial
          strip and an agg-go transfer graph. Compare 90 frames with
          exact dial, caption and background pixels. Verify the edit
          mapping, Auto Gain lock, recall, 125% and 200% sizing and reentry.
    - [x] Add the three X11 forms. Match 90 HWND states outside text
          and reproduce 99 fresh HWND frames byte for byte. Verify
          159 published audio and transfer cases and restore physical
          edits, Auto Gain and Pumpkin in native REAPER.
    - [x] Add all three Cocoa forms and cross-link the AppKit fixture
          for both Mac architectures. Reproduce 99 X11 captures, all
          three REAPER recalls and 159 audio and transfer cases. Match
          the Windows build after excluding its build ID and checksum.
    - [ ] Match caption, graph and LED pixels and review original
          attach-time writeback below the dial minima. Run AppKit and
          verify matched HiDPI states and native Windows and macOS DAWs.
  - [ ] Lightweight Soft Knee Gate editor parity.
    - [x] Port all three published 253 × 178 Windows forms with the
          licensed dial strip and an agg-go transfer graph. Match the
          dials, captions and background in all 51 paired captures.
          Verify gesture mapping, visual limits, automation, recall,
          125% and 200% input and synchronous host callbacks.
    - [x] Add the three X11 forms and match all 51 HWND frames at 1×.
          Verify the graph differences against the four originals.
          Recall physical Threshold edits in all three editions in
          native REAPER and reproduce 396 native audio cases.
    - [x] Add the three Cocoa views and cross-link the AppKit fixture on
          Intel and Apple silicon. Reproduce 60 X11 frames, all three
          native REAPER recalls and 396 audio cases. Compare the rebuilt
          Windows module after excluding build metadata.
    - [ ] Match the graph raster and resolve the retained Win64 DLL that
          returns error 998 under Wine. Verify the original attach and
          automation clamp writebacks against the VST3's saved-state
          preservation. Run AppKit and verify native Windows and macOS DAWs.
  - [ ] Lightweight Soft Knee Limiter editor parity.
    - [x] Port both 326 × 178 HWND classes with the original dial strip
          and an agg-go transfer graph. Compare 96 frames across four
          Win32 releases. Verify the dials, gain meter, LED automation,
          makeup lock, 125% and 200% input, state recall and host reentry.
    - [x] Add both X11 forms and compare all 96 pairs outside captions.
          Verify minimum timing transitions and the live meter, all
          576 reference renders and native REAPER recall in both classes.
          Cross-link the updated Win64 module.
    - [x] Add both Cocoa forms and cross-link the AppKit fixture on both
          Mac architectures. Reproduce all 54 HWND and 58 X11 frames,
          both native Linux REAPER reopens and all 576 audio comparisons.
    - [ ] Match the graph and LED raster and verify a ZIP-specific timing
          caption at the dial minimum against the Series presentation.
          Resolve the retained Win64 load error. Run AppKit and verify
          matched HiDPI states and native Windows and macOS DAWs.
  - [ ] Lightweight Upward Compressor editor parity.
    - [x] Port both 329 × 178 Windows editions with their original dial
          strip and agg-go graph. Match all dial and caption pixels in
          52 paired frames. Verify the retained Win32 form's exact match
          to the archive and pointer edits and reopen for both VST3
          classes in Windows REAPER under Wine.
    - [x] Add both X11 forms. Match the original dials and live readouts
          across 52 states and match the graph and LEDs to HWND. Verify
          native Linux REAPER recall, all 252 original audio cases and
          a fresh Win64 cross-link.
    - [x] Add both Cocoa forms and cross-link the AppKit fixture for
          Intel and Apple silicon. Reproduce 58 X11 frames, the edit
          trace, native Linux REAPER recall and all 252 audio cases.
          Verify Windows against the previous build after masking metadata.
    - [ ] Match the nine fixed captions and the remaining original graph
          and LED edges. Verify attachment writebacks against VST3 saved
          state and resolve the retained Win64 load failure. Run AppKit
          and verify matched HiDPI states and native Windows and macOS DAWs.
  - [ ] Soft Knee Feedback Compressor editor parity.
    - [x] Port the 402 × 128 January and 323 × 128 October ZIP HWND
          editors with the original licensed artwork. Match all 34 captures
          pixel for pixel, including the ZIP's successive one-pixel ratio
          edits. Verify scaling, state, synchronous reentry and independent
          saved-project recall in Windows REAPER under Wine.
    - [x] Port both X11 forms with the shared controls and licensed caption
          masks. Match all 34 original frames and verify 125% and 200%
          pointer input, ZIP same-value host writes, focus, reentry, and
          independent edit recall in native Linux REAPER.
    - [x] Port both Cocoa forms with the exact X11 painter and controls.
          Cross-link the module and AppKit fixture for arm64 and x86-64.
          Reverify all 34 HWND and all 34 X11 states.
    - [ ] Run the native AppKit fixture and compare matched HiDPI states.
          Verify native Windows and macOS DAW attachment, automation and recall.
  - [ ] Soft Knee Feedback Limiter editor parity.
    - [x] Port the January 2010 and September 2008 ZIP 318 × 101 HWND
          editors with their licensed dial strip and release-specific controls.
          Match all 34 client captures pixel for pixel. Verify 125% and 200%
          scaling, host reentry, automation
          and independent project recall in Windows REAPER under Wine.
    - [x] Port both classes to X11 with the shared dial renderer and edit
          mapping and licensed caption masks. Match all 34 captures pixel
          for pixel. Verify 125% and 200% input, resize refusal, reentrant
          attachment and independent
          pointer edits and project recall in native Linux REAPER.
    - [x] Port both 318 × 101 point Cocoa forms with the shared renderer
          captions and release gestures. Cross-link both architectures and
          the AppKit gesture, automation, state and reattachment fixture.
    - [ ] Verify the retained Win64 form and resolve the SKFBLimiter
          prototype. Run the native AppKit fixture, compare HiDPI states
          and verify attachment, automation and recall in native Windows
          and macOS DAWs.
  - [ ] Lookahead Limiter editor parity.
    - [x] Port the 297 × 123 Windows form with agg-go. Match the three dial
          faces and value captions in all five paired captures. Verify typed
          values, Output presets, the host automation and reopen behavior of
          the Processing Mode selector, the meter and 2× pointer input.
    - [x] Add the X11 editor with typed values, both popup menus and
          the live meter. Match nine HWND frames outside the captions.
          Verify native REAPER edits and recall, 54 audio references
          and the rebuilt Win64 module.
    - [x] Add Cocoa native text entry and both popup menus. Cross-link
          the AppKit fixture for Intel and Apple silicon. Reproduce all
          11 X11 frames, the edit trace, native REAPER recall and 54
          original audio cases. Cross-link the Win64 module.
    - [ ] Match the remaining panel and control raster and verify X11
          clipboard and input methods. Resolve the two retained Win64 forms
          that fail to load under Wine. Run AppKit and verify matched HiDPI
          states and native Windows and macOS DAW behavior.
  - [ ] Phase-O-Matic editor parity.
    - [x] Port the published native-scrollbar and retained orange-slider
          383 × 301 forms to HWND. Compare 29 paired states and verify
          original Rate entry, audio-queue behavior and old session
          loads. Recall the archived Rate in Windows REAPER under Wine
          and keep the retained headless class on the DAW panel.
    - [ ] Resolve the 2008 form's audio and control mapping. Match
          remaining dial limits, readouts and the original reopen and
          automation behavior. Resolve the inactive Win64 headless release.
    - [x] Add both 383 × 301 X11 forms and keep the retained headless
          edition on the host panel. Match the original artwork outside
          controls in 29 frames and match all 26 fresh HWND frames.
          Verify native REAPER recalls and all 1,248 audio cases.
    - [x] Add both Cocoa forms and cross-link the AppKit fixture for
          Intel and Apple silicon. Reproduce 26 X11 frames and native
          REAPER recall. Compare the Windows binary after masking build
          metadata and repeat all 1,248 audio cases.
    - [ ] Match caption and scrollbar raster and verify original HiDPI.
          Run AppKit and verify native Windows and macOS DAW sessions.
  - [ ] Phase Rotator editor parity.
    - [x] Capture both 187 × 90 Win32 releases and port the Windows form
          using the original dial frames. Verify pointer and typed values,
          scaling and saved recall in Windows REAPER under Wine.
    - [x] Add the 187 × 90 X11 view and match the dial interiors in all
          12 native-size frames. Verify keyboard entry, REAPER recall
          of physical drag and typed edits, and all 372 original audio
          cases. Cross-link the Windows module.
    - [x] Add Cocoa native text entry and cross-link the AppKit fixture
          for Intel and Apple silicon. Reproduce 13 unchanged X11 frames
          and the REAPER edit and recall. Verify all 372 original audio
          cases and the Windows binary after masking build metadata.
    - [ ] Match the fixed and active-entry typography and the original
          bandwidth writeback. Resolve the Win64 host-panel audio edition.
          Complete X11 clipboard input, run AppKit and verify HiDPI and
          native Windows and macOS DAW sessions.
  - [ ] QR-Filter editor parity.
    - [x] Capture and port the original 280 × 80 HWND editor. Match the
          measured gauge-face pixels and verify centered reopen, host writes,
          drag, steps, wheel, and up to 200% content scale under Wine.
          Verify both parameter edits and saved-project recall in Win64 REAPER.
    - [x] Add X11 with the current redraw. Match all 16 prior Windows
          frames and verify both gauge faces against the originals.
          Verify physical Q and R edits and native REAPER recall.
    - [x] Add Cocoa and cross-link the AppKit fixture for Intel and Apple
          silicon. Reproduce all 16 native X11 and fresh Wine pairs,
          both edits and REAPER recall, and all 117 original audio cases.
    - [ ] Establish redistribution permission for the original background.
          Verify the retained edition against the capture. Run AppKit,
          compare HiDPI and verify saved recall in native Windows and macOS.
  - [ ] Graphic EQ editor parity.
    - [x] Capture all three published 579 × 390 Win32 forms and the
          Win64 host panel. Port the later archive and installer HWND
          with 22 scrollbars and both routing modes. Verify keyboard
          input and recall for both presets in Windows REAPER under Wine.
    - [x] Add the 579 × 390 X11 editor and match 16 original frames
          outside the scrollbars and strip corners. Match the original
          stationary thumb rounding on Linux and Windows. Verify all
          22 controls, both named REAPER presets and all 207 audio cases.
    - [ ] Match the remaining scrollbar, strip and open-editor automation
          behavior. Resolve the ZIP's one-program form and the published
          Win64 host-panel audio contract.
    - [x] Add Cocoa and cross-link the AppKit fixture for Intel and Apple
          silicon. Reproduce all nine X11 frames, both Linux REAPER preset
          recalls and all 207 audio comparisons. Compare the Win64 build
          after excluding its build ID and checksum.
    - [ ] Run AppKit and verify matched HiDPI rendering and native DAWs.
  - [ ] Butterworth Filters editor parity.
    - [x] Capture the eight custom editions, port the 200 × 243 and
          200 × 181 forms plus the 200 × 205 oversampling view to HWND,
          and verify input and reopening under Wine. Keep the splitter
          on the DAW panel.
    - [ ] Match the original dial artwork, header, chart raster and chart
          refresh timing. Resolve artwork permission and capture the
          missing control and DPI states.
    - [x] Add X11 for all eight custom editions. Match 44 captures outside
          captions against HWND, including eight at 1.5×. Verify physical
          edits and fresh REAPER recall for all eight and compare 509
          audio and state captures against the pre-port VST3.
    - [x] Add Cocoa for all eight custom editions and cross-link the
          AppKit fixture for Intel and Apple silicon. Match all 44 prior
          X11 captures and repeat native REAPER recall, the 509 audio
          and state checks and the Windows link.
    - [ ] Verify matched HiDPI captures, saved state and native Windows
          and macOS DAW interactions.
  - [ ] Bugpass Lite editor parity.
    - [x] Capture the three published 325 × 173 Lite editors and port the
          form to HWND in the Bugpass bundle. Match the frequency bar
          exactly across 27 paired captures. Verify edge edits, crossing,
          reattachment and 150% input under Wine.
    - [x] Add the 325 × 173 X11 editor. Match 27 original and nine
          fresh HWND frequency-bar crops. Verify crossing both cutoffs
          and recall in native Linux REAPER and run all 162 audio cases.
    - [x] Add the 325 × 173-point Cocoa editor and cross-link the AppKit
          fixture for Intel and Apple silicon. Repeat the X11, native
          Linux REAPER, Win64 Wine and 162 audio reference checks.
    - [ ] Match fonts, shadows and procedural grain. Verify native
          AppKit, Windows and macOS DAW recall and HiDPI.
  - [ ] Dual Linkwitz-Riley Filters editor parity.
    - [x] Port the published 236 × 235 form to HWND using the original
          dial strip and agg-go plots. Verify menus, registry recall,
          inline entry, the 2 Hz to 20 Hz attachment edit and 150%
          input under Wine. Recall both edited preset slots in Windows REAPER.
    - [x] Add the 236 × 235 X11 editor and match all 76 HWND dial crops.
          Verify physical edits and both presets in native Linux REAPER.
          Repeat the Win64 Wine check and all 78 original audio cases.
    - [x] Add the 236 × 235-point Cocoa editor with all 32 frequency
          choices, numeric entry and six memory slots. Cross-link both
          AppKit fixtures and repeat X11 and Win64 Wine verification,
          native REAPER recall and all 78 original audio cases.
    - [ ] Close the remaining typography, menu, grain and plot raster
          differences. Verify any distinct retained edition and X11 clipboard.
          Run AppKit and compare HiDPI rendering and native host recall.
  - [ ] Simple Linear Phase HP and LP editor parity.
    - [x] Capture the published Windows editors and port the two-parameter
          HP and LP forms to HWND. Verify numerical entry, dial gestures,
          state recovery and 200% input under Wine. Verify the FFT edition
          uses the DAW panel.
    - [x] Add the early one-parameter classes with the fixed Blackman
          filter and no inline entry. Re-export the original 65-frame
          dial design and compare all 119 images. Verify saved frequencies
          and editor attachment for all four classes in Windows REAPER
          under Wine.
    - [x] Port all four forms to X11 using the shared painter. Verify
          dial and keyboard input, cut and paste, focus restoration, 200% sizing and
          native Linux REAPER project recall.
    - [x] Add all four fixed-size Cocoa views with the shared painter
          and native text fields. Cross-link the AppKit fixture and VST3
          module for arm64 and x86_64.
    - [ ] Match the remaining dial and X11 label raster. Run the AppKit
          fixture and verify matched HiDPI rendering and saved recall
          in native DAWs.
  - [ ] Simple Linear Phase Linkwitz-Riley HP and LP editor parity.
    - [x] Port the published 203 × 133 HP and 209 × 133 LP forms to HWND.
          Verify both dials, 200% input, oversampling in the DAW and
          all six published DLL copies by hash. Compare 34 original
          pairs and verify project recall for both classes in Windows REAPER.
    - [x] Add both X11 forms. Match all 36 HWND captures outside the
          captions, verify frequency and order edits and REAPER recall,
          and repeat 564 native audio and state cases against the prior
          port. Cross-build Win64.
    - [x] Add both Cocoa forms and cross-link the AppKit fixture for
          Intel and Apple silicon. Repeat 36 X11 frames, native REAPER
          recall and 564 prior audio and state cases. Compare Win64
          after excluding its build ID and checksum.
    - [ ] Close the dial and caption raster gaps. Run AppKit and verify
          HiDPI rendering and recall in native Windows and macOS DAWs.
          Repeat the race build when scratch space is available.
  - [ ] Vibrato editor parity.
    - [x] Capture and port the published 2009 and retained stitched 134 × 92
          editors to HWND. Verify separate mouse behavior and artwork across
          33 paired screenshots. Keep the headless variant on the DAW panel.
    - [x] Port both 134 × 92 X11 editions with the original dial strip.
          Compare 33 standard states, with dial channel error at most one
          RGB level. Verify 125% and 200% input, host reentry, and pointer
          edits and project recall in native Linux REAPER.
    - [x] Port both 134 × 92-point views to Cocoa and cross-link the
          VST3 and AppKit fixture for arm64 and x86-64.
    - [ ] Match X11 text and the remaining HWND RGB rounding and above-limit
          Depth behavior. Resolve the published Win64 generic audio gap.
          Run AppKit and verify matched HiDPI states and native DAW recall.
  - [ ] Chebyshev Filters editor parity.
    - [x] Capture all seven published 290 × 181 forms. Verify Windows
          editors for the six available published classes and the two
          retained LP classes, including gestures, inline fields, 150%
          input and reopening.
    - [ ] Match text and panel corners and reconcile the older fractional
          order write with the stepped host parameter. Resolve the 2008
          LP, retained mono LP and Type II LP reference and edition gaps.
    - [x] Add all eight 290 × 181 X11 views. Match 59 steady HWND pairs,
          compare 45 original frames, verify physical edits and recall in
          Linux REAPER, and compare 70 fresh HWND frames and 684 audio cases.
    - [x] Add all eight Cocoa forms with edition-specific entry and
          cross-link both AppKit fixtures. Match all 75 X11 frames and
          684 audio comparisons, repeat native Linux recall and compare
          Win64 after excluding build metadata.
    - [ ] Verify native matched-scale captures and DAW interaction.
          Resolve the two scaled Wine source Frequency redraw differences.
  - [ ] Ring Modulator editor parity.
    - [x] Capture the released Win32 wrappers and both mono form sizes.
          Port all four classes to HWND, compare the released dial art and
          input, and verify project recall in Win64 REAPER under Wine.
    - [ ] Match the bevel and background grain. Resolve the retained
          alternate form and the published host-panel x64 edition's
          audio reference.
    - [x] Add all four X11 forms. Compare 60 frames, verify physical
          resets and fresh recall in native Linux REAPER, and match
          120 audio and state cases against the earlier VST3 port.
    - [x] Add all four Cocoa forms and cross-link both AppKit fixtures.
          Repeat all 60 X11 frames, 120 audio and state checks, native
          REAPER recalls and the unchanged Win64 build.
    - [ ] Match remaining captions and HiDPI captures in native DAWs.
  - [ ] Sidechain Compressor editor parity.
    - [x] Capture and port the published 449 × 318 editor to HWND, including
          the sliders, toggles, response plots and native detector picker.
          Verify pointer input, automation, 125% scale and reopening under Wine.
    - [x] Verify selection and clearing of a same-bitness VST2 detector
          with processing stopped, child editor reopening, routed audio,
          and detector chunk recall after reselecting the matching library.
    - [ ] Verify detector selection and replacement with the host processing,
          compatibility with the original detector libraries, and embedded
          project recall in native Windows DAWs.
    - [x] Add X11 with native detector selection and verify cancellation,
          active edit rejection, routed audio and matching chunk recall
          after reselection. Match LED and sampled slider and plot pixels,
          and repeat nine unchanged HWND frames.
    - [x] Add Cocoa with the native VST2 library and bundle chooser.
          Cross-link both modules, AppKit fixtures and test detectors.
          Repeat 11 X11 captures, nine Win64 Wine RGB captures, routed
          audio and saved detector recall.
    - [ ] Match the live plot, captions, control and dialog behavior.
          Verify detector loading and recall in native DAWs, signed
          Mac hosting and any embedded Linux or Mac child view.
  - [ ] Transient Bug editor parity.
    - [x] Port the original 326 × 30 BugWars editor to HWND and keep
          TrBug on the host panel. Verify all 12 matched captures and
          thumb reset with saved Attack in Win64 REAPER under Wine.
    - [x] Add the 326 × 30 BugWars X11 editor. Verify visual states
          against 12 original frames, 2× geometry, gestures, local thumb
          reset, host-only TrBug and fresh native Linux REAPER recall.
          Repeat the Win64 Wine ABI fixture.
    - [x] Add the 326 × 30-point Cocoa adapter with the shared panel
          and thumb controller. Cross-link both AppKit fixtures and
          repeat all 12 unchanged X11 states, native recall and the
          equivalent Win64 build.
    - [ ] Match text, scrollbar and endpoint behavior. Run AppKit and
          verify matched physical HiDPI, native DAWs and the other
          original variants.
  - [ ] Bode Frequency Shifter editor parity.
    - [x] Compare the published light and retained dark 223 × 129 forms.
          Port both to HWND using agg-go and expose the original headless
          variant separately. Verify gestures, scaling and saved sessions
          in Win64 REAPER under Wine.
    - [x] Port both forms to X11. Verify clicks and original dial gestures,
          125% and 200% sizes, and opening saved sessions in Linux REAPER.
    - [x] Port both forms to Cocoa and cross-link both architectures.
          Verify the shared painter at 1× and 2×.
    - [x] Improve all 36 measured Bode X11 title and readout regions
          against the originals with FreeType. Match all 15 prior
          fallback frames and repeat eight native Linux REAPER recalls
          and sample-identical renders.
    - [ ] Match dial lighting, frame texture and remaining caption
          pixels. Verify native DAWs at matched scales.
  - [ ] Stk PitchShift editor parity.
    - [x] Port both original 289 × 47 forms to HWND. Match the distinct
          live captions and repeated attachment writes. Compare all 13,583
          client pixels per state at startup, automation, arrow and reopen.
    - [x] Port both forms to X11. Verify mouse, keys, thumb dragging,
          125% and 200%, and clicks after reopening in Linux REAPER.
    - [x] Port both forms to Cocoa using the shared scrollbar geometry.
          Cross-link an AppKit fixture and module for both architectures.
    - [x] Refine the X11 stock scrollbar with agg-go and render captions
          with FreeType. Across eight matched states, mean RGB error
          dropped from 6.72–7.68 to 4.36–5.27 channel levels using Nimbus
          Sans and to 3.65–4.30 using locally available Tahoma. Verify
          both physical +0.1 semitone edits, fresh Linux REAPER recall
          and a subsequent +0.2 edit.
    - [ ] Match X11 caption spacing, subpixel colors and scrollbar edge
          shades. Verify AppKit and native Windows and macOS DAW operation.
  - [ ] Stk Echo editor parity.
    - [x] Port both 289 × 47 originals to HWND. Verify the edition-specific
          captions and attachment limit and match all client pixels for
          startup, host writes, an arrow edit and reopening.
    - [x] Port both editions to X11 and verify native pointer and key edits,
          reopening in Linux REAPER and scaling up to 2×.
    - [x] Port both forms to Cocoa and cross-link the fixture and module
          on arm64 and amd64.
    - [ ] Match the X11 raster and verify AppKit rendering, matched
          HiDPI captures and native Windows and macOS DAW operation.
  - [ ] Stk Chorus editor parity.
    - [x] Port the two original 289 × 78 forms to HWND. Verify the original
          Long preset depth change on attach, the distinct captions, and
          all 22,542 client pixels in four states per edition under Wine.
    - [x] Port both forms to X11. Verify input up to 2× and open, edit and
          reopen both Long sessions in Linux REAPER.
    - [x] Port both forms to Cocoa and cross-link the module and AppKit
          fixture on arm64 and amd64.
    - [ ] Close X11 font and scrollbar differences. Run the AppKit fixture
          and compare HiDPI captures in native Windows and macOS DAWs.
  - [ ] Stk Reverb editor parity.
    - [x] Port both HWND forms with the original 289 × 27 drawn client
          and the retained 289 × 32 reported size. Match the cold
          caption, updated readouts and all client pixels in four states.
    - [x] Port both forms to X11 and test 1.25× and 2×. In Linux REAPER,
          verify Long attachment, a native T60 edit and saved-project recall.
    - [x] Port both Cocoa forms with the original drawn and reported
          heights. Cross-link the modules and AppKit fixture on both architectures.
    - [ ] Run the AppKit fixture, match X11 fonts and scrollbar artwork,
          and compare HiDPI states in native Windows and macOS DAWs.

#### 7.8.5 Projects awaiting their first editor

These projects have original custom-editor evidence but no VST3 editor yet.
Each item covers the first port to HWND, X11 and Cocoa. Move the item to
7.8.4 when its first platform editor lands. Sizes are the
original client sizes from the
[editor inventory](../vst3go-plugins/docs/research/original-editors.md).

Write each first port in Go as a single `editorkit` editor for all three
platforms, following Lightweight Gate and Freeverb: Go drawing and text,
Go-drawn controls, `native.PopupMenu`, `native.Alert` and `native.OpenFile`
for native menus and dialogs, and drawn popups on X11. Add no editor C or
Objective-C, not even for one platform.

**EQ (7)**

- [ ] [Electri-Q](../vst3go-plugins/plugins/eq/electri-q/testdata/reference/EDITORS.md)
  - [x] Capture five states from the Win32 freeware `AXEQ` release.
        Verify its 619 × 300 editor and same-size active-instance Overview,
        graph edits and 32-program bank callback.
  - [x] Verify the AIXcoustic license embedded in the 2008 freeware
        installer and both earlier installers. Compare retained banks
        with the captured 32-program round-trip bank.
  - [ ] Confirm exact artwork and bank reuse or use authorized external
        data. Port the freeware editor and test multi-instance selection.
        Capture the startup bank before selecting any program. Verify
        the licensed commercial and CM editions separately.
- [ ] [Noname EQ](../vst3go-plugins/plugins/eq/noname-eq/testdata/reference/EDITORS.md)
  - [x] Capture five original DLLs and 35 states. Verify two 718 × 381
        standalone layouts, both 718 × 419 split views, snapshot
        recall and the audible A/B selector in Single mode.
  - [x] Verify the same release terms in the archive and installer
        and locate the standalone and split renderer sources.
  - [ ] Obtain permission for the exact procedural textures and dials.
        Locate the legacy Graphics32 dependencies and their reuse terms.
        Verify full-project recall of all six standalone snapshots.
        Support independent live snapshots, graph settings and the
        Single A/B selector, including its reset on editor reopen.
        Port the separate standalone and split editions.
- [ ] [Posihfopit](../vst3go-plugins/plugins/eq/posihfopit/testdata/reference/EDITORS.md)
  - [x] Capture 54 states across the three standalone and eight shell cases.
        Verify 598 × 282 Posihfopit, 400 × 188 Armyfopit, 332 × 143
        Smallifopit and the 400 × 201 Masterfopit graph client.
  - [x] Verify the matching Posihfopit and Armyfopit archive license.
        Identify the original default artwork and separate skin credits.
  - [ ] Confirm exact artwork and design reuse. Port the three editors
        and editable overview. Reconcile the original channel and
        four-band actions with VST3 classes and implement Armyfopit's
        alternate calculation mode.
- [ ] [Pushtec 5+1A](../vst3go-plugins/plugins/eq/pushtec-5-1a/README.md)
  - [x] Identify the retained installer DLL with the compiled 653 × 262
        form, six PNGs and the 45-program, 17-control resource bank.
  - [ ] Capture the installer editor in a native host. Resolve the joint
        product terms and the separate LCD font rights before porting.
- [ ] [Soul EQ](../vst3go-plugins/plugins/eq/soul-eq/testdata/reference/EDITORS.md)
  - [x] Verify the published 718 × 381 X/Y/Z form and six A–F snapshots.
        Capture the retained 2010 718 × 369 A–P view and its separate
        gestures. Measure snapshot recall within one host program.
  - [ ] Confirm exact procedural renderer reuse permission. Add the
        six independent snapshots and their original automation and
        recall behavior, then port the edition-specific forms.
        Verify the snapshots separately from the four host programs on reopen.
- [ ] [UNIQUE EQ](../vst3go-plugins/plugins/eq/unique-eq/testdata/reference/EDITORS.md)
  - [x] Capture 15 frames across the published 2008 and retained Win64
        360 × 154 forms. Verify their distinct dials and the native
        Pad attenuation at normalized zero. Identify the source artwork.
  - [ ] Support native signed Pad state and measure full project recall.
        Check the native −12 dB state at normalized zero across reopen.
        Resolve the 2010 editor-open failure and retained audio parity.
        Port the matching authorized forms within the release terms.
- [ ] [Valuable EQ](../vst3go-plugins/plugins/eq/valuable-eq/testdata/reference/EDITORS.md)
  - [x] Capture 137 states across all five originals. Verify the 359 × 395
        linked and 489 × 382 stereo forms, four matching strips, native
        dial behavior and the linked editor's same-value Mono write.
  - [x] Verify the retained ValueableKnob.png against the large strip in
        all five DLLs and its first frame against the KnobMan project.
  - [ ] Confirm reuse permission for all four strips within the
        original noncommercial terms. Port both editors with the
        verified external response tables and routing behavior.

**Filter (3)**

- [ ] [Bugpass](../vst3go-plugins/plugins/filter/bugpass/testdata/reference/EDITORS.md)
  - [x] Match 13 paired frames from the identical published 300 × 167
        editors. Verify cutoff modifiers, crossing, wheel and recall.
  - [x] Identify Mully’s GUI credit and the whole-archive release terms.
  - [ ] Confirm Mully’s background and handle artwork reuse. Distinguish
        the 22,050 Hz factory endpoint from the 20,000 Hz manual setting
        in original saved sessions with the same normalized values.
        Port the full editor alongside Lite and resolve the retained form
        and its font reuse separately.
- [ ] Lavaland editor parity.
  - [x] Compare all 17 captures of the two 302 × 195 published originals.
        Verify circular dial motion, stale visuals on host writes and reopening.
  - [ ] Establish permission for the BetaBugsAudio panel, dial and pointer
        artwork. Check whether a same-value 3× edit changes the original
        internal pass count. Port the authorized design and verify native
        DAWs and scaling.
- [ ] Rubberfilter editor parity.
  - [x] Capture 15 states each for the two published 320 × 254 originals.
        Verify the frequency bars, Ctrl fine motion, wheel, linked controls,
        About, power and preset recall.
  - [ ] Establish permission for the Stilianos Doussis graphics. Port
        the authorized original forms and verify native hosts and scaling.
        Verify the distinct linked-control callback order and Futura font terms.

**Distortion (6)**

- [ ] [Christortion](../vst3go-plugins/plugins/distortion/christortion/testdata/reference/EDITORS.md)
  - [x] Capture 62 frames across five 443 × 314 editions. Verify the
        eight- and ten-harmonic forms, live plot and DC differences,
        host writes and program recall. Identify the shared background.
  - [x] Compare the archive donationware and installer freeware terms
        and confirm the same Corcovado backdrop in all five editions.
  - [ ] Confirm permission to reuse the original Corcovado and Cristo
        Redentor artwork. Verify exact modifier behavior on native
        Windows and port the three observed layouts.
- [ ] [Dynamite](../vst3go-plugins/plugins/distortion/dynamite/testdata/reference/EDITORS.md)
  - [x] Capture the 459 × 202 original archive editor and verify its
        identical retained alpha payload, Gain, chart modes and file
        chooser. Measure live geometry edits that change the audio
        while preserving the stored preset dimensions.
  - [x] Identify the actual alpha release terms and verify the prototype
        logo and installer icon are outside the captured chart editor.
  - [ ] Support variable live geometry, profile loading and chart
        actions before porting the matching editor. Confirm reuse
        permission for original code or media if required.
        Verify synthetic 12-to-13-tap and four-to-five-step edits with
        the original saved geometry and measured output pairs.
  - [ ] Resolve the loose DLL's open exception and obtain authorized
        plaintext installers for both encrypted publisher downloads.
- [ ] OpAmp editor parity.
  - [x] Capture 13 states of the original 269 × 120 editor. Verify the gauge
        drag, step and wheel input, stale automation visuals and reopening.
  - [ ] Establish permission for the ITA wordmark and wave artwork. Port
        the authorized view and verify scaling and recall in native DAWs.
        Preserve the gauge position-to-gain mapping and stale pointer
        under host Gain changes.
- [ ] [Scary](../vst3go-plugins/plugins/distortion/scary/testdata/reference/EDITORS.md)
  - [x] Capture 54 frames from all three 300 × 200 originals. Verify the
        two dials, distinct artwork and pointer pixels, and website-only
        value quantization on editor reopen.
  - [ ] Confirm permission for Mully’s graphics and the BetaBugs and
        AiXcoustic marks. Verify each edition’s dial grid, formatting and
        attachment writeback before porting both layouts.
- [ ] Toadstunnel editor parity.
  - [x] Capture default, automated and reopened states of the 335 × 89
        2003 form and the 588 × 193 2008 splitter with the embedded editor.
  - [x] Verify the complete 2003 DLL is embedded in the 2008 splitter
        and both releases share the retained photo and lettering bytes.
  - [ ] Establish permission for the original image and lettering. Capture
        all 11 splitter toolbar modes and Low/High interactions, port both
        verified forms and check scaling and native DAW recall.
- [ ] [Tubster](../vst3go-plugins/plugins/distortion/tubster/testdata/reference/EDITORS.md)
  - [x] Capture the 143 × 292 form and verify its eight gauges, two
        filter spinners and waveform. Measure below-range live gain
        and editor-only filter changes that survive an editor reopen.
  - [x] Verify the released form has an empty artwork payload and
        identify the separately licensed Graphics32 gauge unit.
  - [ ] Confirm exact form reuse permission and measure full project
        recall. Support live gauge values and editable filter stages
        independently of the host controls, then port the matching view.

**Dynamics (5)**

- [ ] Adhesive editor parity.
  - [x] Compare 22 captured states of both 382 × 322 published forms.
        Verify control values, original gain-reduction meter and reopening.
  - [x] Verify the matching DAV notice in the installer and archive.
        Locate the seven Cytomic-named dial, switch and meter resources.
  - [ ] Establish permission for the Cytomic-derived controls and meter.
        Compare raw detector gain reduction with the 40 ms meter during
        driven and silent intervals.
        Verify the retained Win64 form and port matching views with the
        authorized design, then check scaling and native DAW behavior.
- [ ] Audiocation Compressor editor parity.
  - [x] Capture the six original 860 × 186 editors. Match 23 paired
        published mono/stereo frames and verify live gain reduction and recall.
  - [x] Distinguish the published DAV installer notice and the later
        Audiocation notice. Verify the interface design credits.
  - [ ] Establish permission for the Audiocation/Patrik Sneyd design and
        resources. Compare the retained forms, port the authorized views
        and verify automation and native DAW behavior.
        Verify the mono and stereo 20 ms meter averaging and idle clamp.
- [ ] LA4029 editor parity.
  - [x] Capture both 338 × 323 Win32 releases. Verify the distinct dial
        travel, Input/GR/Out meter modes and 5/50/500 ms speed menu.
  - [x] Verify the two release distributions and the retained TbT
        attribution for the shared layout and controls.
  - [ ] Establish permission for the shared TbT-derived layout and
        artwork. Port both editions and verify live metering, gestures,
        automation, scaling and reopening in native DAWs.
        Measure burst-to-silence decay in each speed and meter mode.
- [ ] Multiband Compressor editor parity.
  - [x] Capture 29 published 775 × 307 states. Verify 15 band dials,
        two crossover scrollbars, the display-only Master Gain and 13
        live meters. Record the retained Win64 load error.
  - [x] Verify the historical SlimSlowKnob bitmap in the Win32 DLL and
        the retained PNG against the Win64 strip.
  - [ ] Establish permission for the C3-derived layout and Slim Slow Slider
        dial artwork. Resolve the retained Win64 form, port the authorized
        designs and verify host automation, HiDPI and native DAW recall.
        Verify the 13 meter feeds and decay from untouched startup values.
- [ ] Smooth Multiband Compressor editor parity.
  - [x] Capture 14 original 800 × 402 states. Verify the 21 dials,
        Shift-linked thresholds, switches, bypass, static transfer
        plots during processing and pixel-exact reopening.
  - [x] Compare the original background, switches and dial strip with the
        retained resources. Verify the retained Scott Kane credit.
  - [ ] Establish permission for the Scott Kane graphics. Port the
        authorized design and verify gestures, automation, scaling and
        recall on supported platforms.
        Compare the static curves numerically and replay Shift-linked edits.

**Delay (1)**

- [ ] FeedBUG editor parity.
  - [x] Capture the September 2004 302 × 227 form and the May, April
        and February 2005 298 × 223 form. Match all 13 frames between
        the three later binaries. Record the two Distance mappings,
        the initially hidden early Gain widgets and the X/Y drag and recall.
  - [x] Find the early background double-click handler and the matching
        Gain control declarations in the released and retained forms.
  - [ ] Establish permission for the original BetabugsAudio background,
        dials and X/Y graphics. Resolve the retained February DSP and class.
        Verify full-project Gain recall and below-range audio in the early
        DLL.
  - [x] Verify the early Gain reveal and hide, below-range track callback,
        physical drag to 7.46 and reopening with a reset thumb in Wine.
  - [ ] Port verified editions with the authorized artwork and verify
        control edits, host automation and reopen on each platform.

**Reverb (1)**

- [ ] [Dynamic Convolution Plugin](../vst3go-plugins/plugins/reverb/dynamic-convolution-plugin/testdata/reference/EDITORS.md)
  - [x] Capture the 524 × 375 ZIP PCM-row editor and the identical
        524 × 366 installer and profiler panels. Verify the real
        `.dyn` chooser, live dimensions, Gain and graph preview.
  - [x] Identify the January PCM-row ZIP and the later installer and
        profiler. Keep the accompanying guitar response external.
  - [ ] Confirm permission for both discontinued forms. Check a generated
        profile with a deterministic impulse and change the live grid
        from 32 × 8 to 16 × 4 at fixed gain. Then resolve live response
        replacement and saved identity for both import routes.

**Spatial (7)**

- [ ] [Digital Crosstalk Cancellator (DCC)](../vst3go-plugins/plugins/spatial/digital-crosstalk-cancellator-dcc/testdata/reference/EDITORS.md)
  - [x] Match both release descriptors and eight original editor frames.
        Verify the Left and Right click sequence and the original route
        surviving an editor reopen.
  - [ ] Confirm permission for the original BetabugsAudio form.
        Verify the first post-reopen Left click on native Windows.
        The first two clicks use the previous checkbox mark and send
        stereo then right-only. Match the 368 × 150 editor and heading.
- [ ] [DualWideBug](../vst3go-plugins/plugins/spatial/dualwidebug/testdata/reference/EDITORS.md)
  - [x] Capture 34 frames across both 206 × 320 editions. Match the exact
        background, width strip and slider assets. Verify the frequency
        slider, width gestures and published Graphics32 warnings.
  - [ ] Confirm reuse permission for the three BetaBugs assets. Probe
        the same published and retained DLLs on native Windows. In Wine
        the published width stays at zero and the retained build rejects
        host width writes. Then port both edition-specific editors.
- [ ] [HRTF 3D](../vst3go-plugins/plugins/spatial/hrtf-3d/testdata/reference/EDITORS.md)
  - [x] Capture 46 frames from all three mapped 307 × 284 editions.
        Verify the orbit, zoom, signed azimuth, 2009 measurement cloud
        and exact mesh and response hashes.
  - [ ] Confirm reuse permission for the shared Head.3ds model. Compare
        the native original impulse after a negative-angle drag whose
        host getter reads zero and after setting 320° via the host.
        Verify later retained DLLs and keep the response files external.
- [ ] [PhaseBug](../vst3go-plugins/plugins/spatial/phasebug/testdata/reference/EDITORS.md)
  - [x] Capture both mono and stereo 316 × 309 panels in the installer
        and collection. Verify layout and gesture traces, including the
        stereo detector activation and the mono fading value readout.
  - [x] Replay Detect off and on twice in the published stereo edition
        at 44.1 kHz and 4,096 frames. Each mode finishes 40 callbacks
        in Wine. Detect sends two edits at callback 17 to ±25.826°
        and changes audio from callback 18.
  - [ ] Confirm reuse permission for Mully's backgrounds, overlays and
        bubbles. Verify collection detector recall, other block sizes
        and native Windows before porting both layouts.
- [ ] [Spinbug](../vst3go-plugins/plugins/spatial/spinbug/testdata/reference/EDITORS.md)
  - [x] Capture and compare 60 frames from four 454 × 237 editors.
        Verify edition-specific speed dials, Type and Colour selectors
        and program recall. Identify the shared images and font.
  - [ ] Confirm reuse permission for Mully's skin and dial artwork
        and xpaider's restricted-embedding font. Capture an active
        DSP transition when Colour goes from 8 to 1 in the archive and
        8 to 16 in the retained release. Port both edition-specific views.
- [ ] [Surround to Stereo](../vst3go-plugins/plugins/spatial/surround-to-stereo/testdata/reference/EDITORS.md)
  - [x] Capture the 2005 ITA 148 × 172 speaker schematic and the 2006
        AiXcoustic 300 × 240 room illustration. Verify that both stay
        pixel-identical across click grids and reopen, including Setup 5
        in the 2006 editor. Record the source and exact artwork hashes.
  - [x] Identify the hidden 2005 import handler and its 32 × 32 source
        region. The 2006 picker is unbound, and all five 2006 HRTF
        resources match the retained external files byte for byte.
  - [ ] Confirm reuse permission for both illustrations. Check whether
        native Windows focus, keyboard or changes to original visibility
        expose the 2005 picker, then port the edition-specific panels.
- [ ] [Tina-Turner](../vst3go-plugins/plugins/spatial/tina-turner/testdata/reference/EDITORS.md)
  - [x] Capture the April 2005 single-Angle 245 × 269 editor, including
        rotation, idle/active opacity, host automation and reopen.
        Verify the default 0° audio activation on editor attachment.
  - [x] Verify the April DLL contains both retained single-Angle image
        payloads. The older `TINA` Punch form is a separate revision.
  - [ ] Confirm reuse permission for the portrait and stripes. Compare
        a reopened session activated solely by opening at 0° with an
        untouched instance while both views are closed. Locate the
        January DLL and verify the audible Punch edition.

**Synth (1)**

- [ ] [FunKEYS](../vst3go-plugins/plugins/synth/funkeys/testdata/reference/EDITORS.md)
  - [x] Capture 12 identical 300 × 225 original frames. Trace image
        container clicks and drags to four wavetable reads and identify
        the exact BetaBugs background and masked dial overlay.
  - [x] Match the external float tables to STK 4.2.0 PCM exactly.
        Verify the same values from the separately licensed STK 5.0.1
        sources. In Wine a click reads four tables, emits no host
        MIDI and faults on the first preview render.
  - [ ] Verify permission for both BetaBugs images. Trace one click and
        its first stereo callback in a native Win32 VST2 host with
        event support. Port using the existing external table contract.

**Hosting (2)**

- [ ] [Plugin Wrappers](../vst3go-plugins/plugins/hosting/plugin-wrappers/testdata/reference/EDITORS.md)
  - [x] Identify the released templates and compare native and generic
        Simple Delay children. Capture 23 original states and verify the
        Merger creator's ten-control DLL and layout before its editor fault.
  - [x] Verify the retained DAV template units offer MPL 1.1 or
        FPC-modified LGPL 2.1. Four published creator installers have
        no separate license page. Child plugins and user-supplied
        strip art have independent terms.
  - [ ] Provide the hosting and child-state contract in 7.7. Test
        the existing ten-control two-delay Merger at effEditOpen
        in native Win32. Port template strips, child placement and
        generic fallback. Resolve the protected Split 661D release.
- [ ] [VST interfaced ASIO-Host](../vst3go-plugins/plugins/hosting/vst-interfaced-asio-host/testdata/reference/EDITORS.md)
  - [x] Capture both layouts across all five originals. Compare the
        identical 251 × 104 pair and identical 332 × 236 trio. Verify
        dummy-driver selection, the memo, short-circuit and reopen.
  - [x] Verify the 2010 and 2011 installer license pages match the
        archive terms. The retained 332 × 236 form uses stock controls
        and the underlying Pascal unit has the dual DAV source grant.
  - [ ] Establish real driver callbacks on native Windows using the
        February 2010 release. Wine Dummy delivered zero callbacks.
        Measure a stereo loopback with short circuit toggled, then
        implement transport, device state and both editors.

**Misc and utility (1)**

- [ ] PhaseAdjustment editor parity.
  - [x] Probe all six checksummed binaries. The early Win32 uses host
        controls, including in REAPER under Wine. The five later binaries
        fault in effOpen. Both custom DLLs contain the authorized 192 × 192
        stitched dial. Verify the current VST3 keeps the early host panel.
  - [ ] Run the retained custom Win32 build through effOpen and
        effEditOpen on native Windows. If it attaches, drag across
        the phase wrap and verify state after reopening. Then confirm
        DSP and edition mapping before porting the licensed dial.

#### 7.8.6 Host-panel editions

- [ ] Verify original host-provided variants still expose their controls
      through the DAW panel and preserve their edition-specific behavior.
  - [x] Confirm all four Audio2Midi Trigger binaries use the host panel.
        Verify the VST3 returns no plug-in view and exposes its parameters.
  - [x] Confirm all six captured Hysteresis binaries use the host panel.
        Verify that the Linux VST3 returns no view and exposes both gains.
  - [x] Verify the ten projects whose captured originals use the host
        panel. All 19 Linux VST3 classes return no custom editor and expose
        93 named parameters. Verify all 77 ordinary editable controls,
        15 program-selector descriptors and the crossover readout.
    - [x] [ParametricEQ](../vst3go-plugins/plugins/eq/parametriceq/README.md)
    - [x] [Linear Phase Frequency Crossover](../vst3go-plugins/plugins/filter/linear-phase-frequency-crossover/README.md)
    - [x] [Simple Linkwitz-Riley Crossover](../vst3go-plugins/plugins/filter/simple-linkwitz-riley-crossover/README.md)
    - [x] [SimpleFilter](../vst3go-plugins/plugins/filter/simplefilter/README.md)
    - [x] [Weighting Filter](../vst3go-plugins/plugins/filter/weighting-filter/README.md)
    - [x] [Analogue Mojo](../vst3go-plugins/plugins/distortion/analogue-mojo/README.md)
    - [x] [TanhWaveshaper](../vst3go-plugins/plugins/distortion/tanhwaveshaper/README.md)
    - [x] [Limiter](../vst3go-plugins/plugins/dynamics/limiter/README.md)
    - [x] [ModDelay](../vst3go-plugins/plugins/delay/moddelay/README.md)
    - [x] [Headphone Mix](../vst3go-plugins/plugins/spatial/headphone-mix/README.md)
  - [ ] Keep the host-panel editions of projects with a custom editor, such
        as the x64 builds of Simple Gate, Simple Sample Delay and Graphic EQ,
        on the DAW panel. The product items in 7.8.4 track each one.

#### 7.8.7 Editor acceptance

- [ ] Record acceptance for each class and platform. Compare the plugin-drawn
      area against the original at the same size, preset and control state.
      Compare screenshots at 1× and supported HiDPI scales and replay inputs
      that exercise control states, meters and plots. Exercise each editor in
      a native DAW, including focus, resizing where supported, host automation,
      preset changes, and closing and reopening a saved project. Confirm the
      editor has no C or Objective-C. Keep the per-class checkbox open for any
      outstanding difference, reference gap or remaining editor C.

#### 7.8.8 Editor C removal

Every editor becomes Go only (see [7.8](#78-original-editor-parity)). The
companion's editors still carry about 47,800 lines of C and Objective-C in
433 files outside `testdata`: 88 plugins plus `internal/convoeditor`,
`internal/fixedpanel` and `internal/winstockscroll`. They cover windows,
presentation, input, text and native controls. Move them onto
`pkg/ui/native` and `editorkit` so that each editor is a single Go editor
for all three platforms. Hosted third-party code stays C:
`internal/sidechaindetector` and `internal/soundtouch` are out of scope.

Port each plugin the way Lightweight Gate and Freeverb were ported. Record
the old editors' captures and traces first (X11 at depth 24 and 16, Wine
HWND, Cocoa on the Mac), then delete the C, compare with the new editor and
shrink the allow-list in the same commit. Any remaining pixel difference
must be an old bug or a documented approximation in the product's
`EDITORS.md`.

- [x] Add `scripts/check-editor-c.sh` to the companion with an allow-list of
      the remaining editor C files, run it in CI and only ever shrink the list.
      433 files remain (2026-11-30).
- [x] Port `internal/davpanel`'s X11 window and drawn menu. Lightweight Gate
      and SubBoost give byte-identical X11 captures and gesture traces with the
      old C and the new Go path.
- [x] Port `internal/davpanel`'s and `internal/cocoa`'s AppKit code. The
      container is pure Go over purego, the surface is a `native.Window`.
      On an arm64 Mac the Cocoa harnesses of 49 plugins give byte-identical
      captures and traces with the old Objective-C; 20 fail identically
      before and after (harness drift), Parametri-Q Lite is not
      deterministic run to run, and 7 harnesses do not build or need
      special arguments.
- [x] Migrate Lightweight Gate onto `editorkit` and delete its editor C.
      X11 and Wine HWND frames and gesture traces are byte-identical to the
      previous editors for dial drag, angle drag and Ctrl reset, and so are
      all 54 Retina Cocoa captures and the edit trace of
      `editor-cocoa-host.m` on an arm64 Mac.
- [x] Migrate Freeverb onto `editorkit` and delete its editor C. Windows and
      macOS show the preset menu and About box through `native.PopupMenu`
      (with `MenuItem.Radio`) and `native.Alert`; X11 draws them with a
      sampled copy of the core font "fixed". All 48 X11 captures at depth 24
      and 16, including the open menu and About box, the 38 Wine HWND frames
      at 1×, and the 40 Cocoa outputs on an arm64 Mac are byte-identical to
      the previous editors. The Windows 2× frame is now fully repainted.
      `native`'s X11 `Pump` makes a round trip first, so a host that sends
      input and then fires the timer once sees it handled, as with Xlib.

Shared building blocks, needed before most of the plugins below:

- [x] Migrate Simple Gate (Win32 stock controls) the same way, as the pilot
      for `internal/winstock`. (2026-11-29) — the X11 and Cocoa editors are
      one Go `editorkit` view that repeats each former drawing: X wide-line
      arrows, a sampled core Helvetica at 6 to 88 pixels and the palette
      through the new `native.Window.AllocColor` (the server's `AllocColor`,
      which rounds differently from the frame conversion at depth 16), and
      on macOS parts rendered from the former AppKit drawing on a Mac. The
      Windows editor creates the same stock STATIC and SCROLLBAR controls
      from Go through the new companion `internal/winstock` (x/sys/windows,
      tested under Wine), so Windows and Wine draw them as before. All 120
      X11 frames at content scales 0.5 to 8 and the edit trace are
      byte-identical to the C editor under Xvfb at depth 24 and 16, so are
      the 22 Retina frames and the trace of the new `editor-cocoa-host.m` on
      an arm64 Mac, and so are the 144 frames and the trace of the rewritten
      `editor-win-probe.c` under Wine 11.
- [x] Fix Simple Gate's processor tests on arm64 macOS. (2026-11-29) —
      `param.Parameter.Denormalize` let arm64 fuse `Min+n*(Max-Min)` into an
      FMA, so the 0 dB default of a -96 to 1 range read back as 3.6e-15
      there. The product is now rounded first, as on amd64; a new param test
      fails on an arm64 Mac without the fix. The companion's macOS and
      Windows CI step now runs Simple Gate's tests.
- [ ] Render text in Go instead of FreeType, fontconfig, Xft, core X fonts,
      CoreText and GDI: Wine-sampled glyph masks where the original used
      Tahoma or MS Sans Serif, a Go sfnt rasteriser otherwise. About 19
      plugins carry `editor_fonts_*` and 8 `editor_text_*` files; 54 X11 C
      files use Xft, FreeType or core fonts.
- [ ] Replace the C for Win32 stock controls (SCROLLBAR, EDIT, COMBOBOX,
      BUTTON in 23 files) by creating the same controls from Go through the
      companion's `internal/winstock`, as Simple Gate does (decided
      2026-11-29: Wine 11 draws them through uxtheme, which a Go-drawn copy
      would have to emulate). (2026-11-30) — partial: ITA Phaser, Simple
      Crosstalk Cancellation, Audio Amelioration and Party-Delay create
      their SCROLLBAR, BUTTON, COMBOBOX, STATIC, trackbar, tab control and
      status bar from Go, with GDI text, DIB blits and mouse capture through
      `winstock`, which has Wine-run tests. The new
      `internal/winstock/testdata/hwnd-parity.c` replays a per-plugin
      script; under Wine 11 all 74 frames and the four edit traces are
      byte-identical to the former C editors, and each recording repeats
      run to run. Remaining: the other 24 stock-control editors (most still
      have X11 or Cocoa C too) and EDIT, which none of these four use.
- [ ] Replace the AppKit controls (NSTextField, NSPopUpButton, NSTextView,
      NSButton in 21 files) with Go-drawn ones.
- [ ] Move the 13 `TrackPopupMenu` users to `native.PopupMenu` or a drawn
      menu, and the 5 plugins with file dialogs to `native.OpenFile` (Linux
      keeps zenity).
- [ ] Port `internal/convoeditor`, `internal/fixedpanel` and
      `internal/winstockscroll`.

Plugins, grouped by the platforms whose editor is still C:

- [ ] Windows only (24). Their X11 and Cocoa editors already run on Go
      `davpanel`. Give `davpanel` a Windows path and move each editor onto
      it or onto `editorkit` where its X11 raster already equals the Wine
      HWND captures: Bass Baron, SubBoost, Party-Delay, 2-Band Distortion,
      Chebyshev Waveshaper, Exciter, Lightweight Feedback Limiter, Simple
      Feedback Compressor, Transient Bug, Hum Removal, QR-Filter, Audio
      Amelioration, Flanger, ITA Phaser, Simple Chorus, Spin Bug Lite,
      Split Harmonizer, ConvoFX, ConvoFXLite, Quadrophonics, Quadropolis,
      Simple Crosstalk Cancellation, Noise Reduction and Spectral Gate.
      (2026-11-30) — partial: Party-Delay, Audio Amelioration, ITA Phaser
      and Simple Crosstalk Cancellation have no editor C left; their
      Windows editors create the original stock controls from Go (see the
      stock-control item above).
- [ ] X11 and Windows (10), with Cocoa already in Go: StereoMeter,
      Lightweight Feedback Compressor, Lightweight Soft Knee Compressor,
      Lightweight Soft Knee Limiter, Lightweight Upward Compressor,
      ChunkDemo, Graphic EQ, Phase-O-Matic, Ring Modulator and SoundTouch
      based Pitch Shifter.
- [ ] Windows and Cocoa (1): Amp Sim.
- [ ] All three platforms (53):
  - [ ] Analysis: Barberpole Tuner, BetaMeta, Third Octave Analyser,
        TunaBUG.
  - [ ] Bass and delay: Bass Extender, Degrading Delay, Simple Sample
        Delay, Stk Echo, Variable Delay.
  - [ ] Distortion: Advanced Clipper, Decimator, Oversampled Tanh.
  - [ ] Dynamics: Enhanced Gate, Hard Knee Compressor, Lightweight
        Dynamics, Lightweight Multiband Compressor, Lookahead Limiter,
        Sidechain Compressor, Simple Compressor (January 2010), Simple Gate
        (the `winstock` pilot above), Simple Limiter, Soft Knee Feedback Compressor, Soft Knee Feedback
        Limiter.
  - [ ] Education: Compander, Sigma Delta.
  - [ ] EQ and filters: EeeekU, Parametri-Q Lite, Tiny-Q, Bugpass Lite,
        Butterworth Filters, Chebyshev Filters, Dual Linkwitz-Riley Filters,
        Linear Phase Butterworth, MoogVST, Phase Rotator, Simple Linear
        Phase HP and LP, Simple Linear Phase Linkwitz-Riley HP and LP.
  - [ ] Modulation and pitch: Ather, Barberpole Flanger, Stk Chorus,
        Vibrato, Bode Frequency Shifter, Granular Pitch Shifter, Stk
        PitchShift.
  - [ ] Reverb: Plate Reverb, Stk Reverb.
  - [ ] Synths: 2-Oszillator Synth, Simple Sampler, Simple Sine Synth,
        Vocoder.
  - [ ] Utilities: Dither & Noiseshaper, VST Host Opcode Logger, VST Pascal
        Script.
- [ ] When the allow-list is empty, make the ratchet reject every C, header
      and Objective-C file outside `testdata` and the hosted third-party
      packages, drop the allow-list, and remove the companion's C toolchain
      requirements that only the editors needed (Xft, FreeType, fontconfig,
      Cocoa frameworks in `#cgo` lines).

## Phase 8: Release Readiness

- [x] Document caller-driven parameter smoothing in `pkg/framework/param`.
- [ ] Keep architectural guardrails enforced.
  - [ ] Nothing enforces them yet. Add a `depguard` rule to `.golangci.yml`
        that keeps `pkg/` from importing `algo-*`, `synthkit` or
        `vst3go-plugins` code, so CI catches DSP or product code drifting back.
- [ ] Keep retained runtime packages tested and documented.
- [ ] Confirm the public API boundary is stable enough for downstream repos.
- [ ] Decide supported release scope explicitly.
  - [ ] Linux/macOS only, or include Windows.
  - [x] Runtime-only, with higher-level features delegated to companion repos.
        The README's Scope section and the Repo Boundary above state it, and
        the pcjv.de ports keep DSP in `algo-*` and products in `vst3go-plugins`.

## Ongoing Rules

- [ ] If work belongs in `synthkit`, remove it from this file instead of duplicating it here.
- [ ] Avoid standalone roadmap documents; merge planning back here.
- [ ] Before adding a new abstraction, check whether it belongs in `vst3go` or in a higher-level companion repo.
