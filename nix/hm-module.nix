# Takes the default package as a function argument rather than importing the
# flake, so this file has no dependency on flake.nix and can be unit-checked
# on its own (nix/checks/hm-module.nix). `packageFor` is `system: derivation`;
# resolving it against a concrete system happens below, inside the module's
# own `config`, never in `imports` — `pkgs` is itself config-defined
# `_module.args` in home-manager, so an `imports` list computed from
# `pkgs.stdenv.hostPlatform.system` would be infinite recursion.
{packageFor}: {
  config,
  lib,
  pkgs,
  ...
}: let
  cfg = config.programs.hookyard;

  # Build-time gate: `hookyard validate --build-time` applies every static
  # manifest rule, plus the exec runnable rules for execs whose store root is
  # present in the sandbox, skipping execs the build cannot see. With
  # `cfg.manifests == []` the `imap0` below yields `[]` without ever forcing
  # this derivation, and `manifestFlags` below is already `""` in that case,
  # so the `--allow-empty` branch on `installCommand` stays reachable exactly
  # as before.
  validatedManifests = pkgs.runCommand "hookyard-manifests-validated" {} ''
    ${cfg.package}/bin/hookyard validate --build-time \
      ${lib.concatMapStringsSep " " (p: "--manifest ${lib.escapeShellArg p}") cfg.manifests}
    mkdir -p $out
    ${lib.concatStringsSep "\n" (lib.imap0 (i: p: "cp ${lib.escapeShellArg p} $out/${lib.fixedWidthNumber 2 i}-${baseNameOf p}") cfg.manifests)}
  '';

  # Index-prefixed so two manifests sharing a basename cannot collide, and so
  # the copy order is cfg.manifests' order.
  validatedManifestPaths =
    lib.imap0 (i: p: "${validatedManifests}/${lib.fixedWidthNumber 2 i}-${baseNameOf p}")
    cfg.manifests;

  # The aggregation point (§8): the marker strip that removes hookyard's rows
  # on re-render does not record which manifest produced a row, so a second
  # per-repo invocation would strip the first repo's rows and those handlers
  # would vanish with no error. Consumers contribute to this one list; they
  # cannot express a second invocation.
  #
  # Renders `validatedManifestPaths`, not `cfg.manifests`: the build-time gate
  # above is structural, not incidental — there is no path by which
  # activation can install a manifest the build did not accept, because the
  # only paths it is handed here are outputs of the accepting derivation.
  manifestFlags = lib.concatMapStringsSep " " (p: "--manifest ${lib.escapeShellArg p}") validatedManifestPaths;

  # §9: the router path is a stateDir-relative symlink (`<stateDir>/bin/hookyard`)
  # that `hookyard install` itself atomically creates/repoints at the running
  # binary every time it runs — never the store path, which would churn all
  # four engines' config on every hookyard bump and invalidate Codex's
  # per-entry hook trust hash, and never `config.home.profileDirectory`
  # either, since that path itself flips depending on which home-manager
  # activation mode last ran on the host (NixOS submodule `nh os switch` →
  # `/etc/profiles/per-user/<user>`, vs standalone `nh home switch` →
  # `~/.nix-profile`), which used to break hooks after every flip (issue
  # #61). `claudeHooks`/`claudeOverlay.merged` below render this same value
  # into Claude's `command` fields, and `installCommand` passes it as
  # `--router-path` for the router table `install` writes — one router path,
  # two renderers of it, and that is precisely the invariant that both read it
  # from the same `cfg.stateDir` so the table and the emitted commands never
  # disagree about what they name.
  routerPath = "${cfg.stateDir}/bin/hookyard";

  # §9: hookyard is invoked by its **store** path here, because a store path
  # is a dependency of the generation and so is always present during
  # activation — and that running store-path binary is exactly what resolves
  # `os.Executable()` when `install` repoints the router symlink — while the
  # **stateDir symlink** (`routerPath` above, not a profile path any more) is
  # what gets emitted via --router-path for the three engines to call at
  # hook-fire time.
  installCommand = lib.concatStringsSep " " (
    [
      "env"
      "PATH=\"${lib.makeBinPath [pkgs.jq pkgs.coreutils]}:$PATH\""
      "${cfg.package}/bin/hookyard"
      "install"
    ]
    ++ lib.optional (manifestFlags != "") manifestFlags
    # An empty list must render as "nothing registered", not as "skip the
    # invocation" — skipping would leave the previous generation's rows and
    # table.json live, so handlers a consumer just removed would keep firing
    # with nothing registering them any more.
    ++ lib.optional (cfg.manifests == []) "--allow-empty"
    ++ [
      # Never a store path here (§9): see routerPath's comment above.
      #
      # Every path below goes through escapeShellArg. These values come from
      # the operator and from consumer modules, and they are interpolated into
      # a bash line that `home-manager switch` runs with the user's own
      # privileges — so a value carrying `$(...)`, a backtick or `$VAR`
      # executes at activation time, and one carrying whitespace truncates the
      # flags after it (Go's flag package stops at the first non-flag
      # argument), silently resolving their defaults against the real $HOME.
      # Double quotes would stop only the second of those; single-quoting is
      # what stops both. checkShellSafe in the binary cannot help here: it runs
      # after bash has already parsed the line.
      "--router-path ${lib.escapeShellArg routerPath}"
      "--state-dir ${lib.escapeShellArg cfg.stateDir}"
      "--codex-config ${lib.escapeShellArg cfg.codexConfig}"
      "--cursor-hooks ${lib.escapeShellArg cfg.cursorHooks}"
      "--agy-hooks ${lib.escapeShellArg cfg.agyHooks}"
      "--grok-hooks ${lib.escapeShellArg cfg.grokHooks}"
      (lib.concatMapStringsSep " " (p: "--pi-settings ${lib.escapeShellArg p}") cfg.piSettings)
    ]
  );

  # No import-from-derivation: this only ever produces a derivation, never
  # `builtins.readFile`/`fromJSON` over it, so a consumer referencing it does
  # not force a build at eval time. That matters for a darwin host evaluated
  # from a linux machine — forcing a build would need an aarch64-darwin
  # hookyard, which a linux machine cannot produce without a remote builder.
  emitClaudeHooks = extraArgs:
    pkgs.runCommand "hookyard-claude-hooks.json" {} ''
      ${cfg.package}/bin/hookyard emit --engine claude-code \
        --router-path ${lib.escapeShellArg routerPath} \
        --state-dir ${lib.escapeShellArg cfg.stateDir} \
        ${extraArgs} \
        > $out
    '';

  # Turning hookyard off must leave a working Claude Code without costing a
  # build, so the disabled branch never touches `cfg.package`. A set
  # `claudeOverlay.base` is copied verbatim, never read at eval time:
  # nix-config's `base` is itself a derivation (`nix-settings-json`), so
  # reading it would be IFD. The copy assumes a consumer-authored `base`
  # carries no hookyard-marked rows to strip.
  claudeHooksDrv =
    if cfg.enable
    then emitClaudeHooks ""
    else pkgs.writeText "hookyard-claude-hooks.json" "{\n}\n";

  claudeOverlayMergedDrv =
    if cfg.claudeOverlay.base == null
    then claudeHooksDrv
    else if cfg.enable
    then emitClaudeHooks "--base ${lib.escapeShellArg cfg.claudeOverlay.base}"
    else pkgs.runCommand "hookyard-claude-overlay.json" {} "cp ${lib.escapeShellArg cfg.claudeOverlay.base} $out";
in {
  imports = [
    (lib.mkRemovedOptionModule ["programs" "hookyard" "claudeSettings"]
      ''
        hookyard no longer writes Claude Code's settings.json itself
        (noamsto/hookyard#29). Point Claude Code's own `--settings` flag at
        `config.programs.hookyard.claudeOverlay.merged`, optionally setting
        `programs.hookyard.claudeOverlay.base` to an existing overlay file
        for it to merge hookyard's entries into.
      '')
  ];

  options.programs.hookyard = {
    enable = lib.mkEnableOption "hookyard, the cross-engine agent hook router";

    package = lib.mkOption {
      type = lib.types.package;
      default = packageFor pkgs.stdenv.hostPlatform.system;
      description = "The hookyard package to install and invoke.";
    };

    manifests = lib.mkOption {
      type = lib.types.listOf lib.types.path;
      default = [];
      description = ''
        The shared list of handler manifests, rendered into all four
        engines' native config by one `hookyard install` invocation (§9).
        Consumer modules contribute their own paths here; contributions
        merge across modules. A consumer contributes data, and never its own
        hookyard input or its own activation entry that calls
        `hookyard install` directly.
      '';
    };

    stateDir = lib.mkOption {
      type = lib.types.str;
      default = "${config.xdg.stateHome}/hookyard";
      description = "Directory the router reads its handler table from and writes records to.";
    };

    # These five exist for two reasons. First, determinism: without them
    # `install` would resolve its targets from CLAUDE_CONFIG_DIR/CODEX_HOME/
    # $HOME in the activation environment — the same environment this module
    # already refuses to trust for `jq` above — and a correct registration
    # written to a file no engine reads is a §5 fail-open. Second, they are
    # the operator's lever: a user who genuinely sets CLAUDE_CONFIG_DIR, or
    # whose settings.json is managed by another Nix module, needs somewhere
    # to point hookyard, and this is it.
    codexConfig = lib.mkOption {
      type = lib.types.str;
      default = "${config.home.homeDirectory}/.codex/config.toml";
      description = "Codex config.toml to render hookyard's registration into.";
    };

    cursorHooks = lib.mkOption {
      type = lib.types.str;
      default = "${config.home.homeDirectory}/.cursor/hooks.json";
      description = "Cursor hooks.json to render hookyard's registration into.";
    };

    agyHooks = lib.mkOption {
      type = lib.types.str;
      default = "${config.home.homeDirectory}/.gemini/config/hooks.json";
      description = "agy hooks.json to render hookyard's registration into.";
    };

    grokHooks = lib.mkOption {
      type = lib.types.str;
      default = "${config.home.homeDirectory}/.grok/hooks/hookyard.json";
      description = "Grok-native hooks file to render hookyard's registration into.";
    };

    piSettings = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      default = ["${config.home.homeDirectory}/.pi/agent/settings.json"];
      description = ''
        Pi settings.json files to render hookyard's registration into; a
        bridge lands in bin/ beside each one. List-valued: one bridge is
        installed per entry. hookyard has no notion of what each entry is
        for — deciding what belongs in the list, and why, is left entirely
        to the consumer.
      '';
    };

    # Claude never gets a `claudeSettings`-shaped destination string:
    # hookyard cannot write settings.json for Claude Code by construction, so
    # there is nothing here for an operator to point at a real file the way
    # codexConfig/cursorHooks/agyHooks/grokHooks/piSettings do. What Claude
    # gets instead is a store path the consumer's own Nix wires in as the
    # `--settings` overlay.
    claudeHooks = lib.mkOption {
      type = lib.types.package;
      readOnly = true;
      description = ''
        The store file holding only hookyard's own `{"hooks": {...}}` block:
        one matcher-less route row per Claude Code catalog event, or `{}`
        when `enable = false`. Do **not** wire this as Claude Code's
        `--settings` overlay: it carries none of the consumer's
        `statusLine`, `enabledPlugins`, `extraKnownMarketplaces` or
        `permissions` — that overlay is `claudeOverlay.merged`. This
        option exists so `claudeOverlay.merged` has something to fall back to
        when `claudeOverlay.base` is unset, and for a consumer that wants the
        raw hooks block for some other purpose.
      '';
    };

    claudeOverlay = {
      base = lib.mkOption {
        type = lib.types.nullOr lib.types.path;
        default = null;
        description = ''
          An existing Claude Code `--settings` overlay — the file already
          carrying the consumer's `statusLine`, `enabledPlugins`,
          `extraKnownMarketplaces` and `permissions` — for `claudeOverlay.merged`
          to merge hookyard's hook entries into, preserving every other key
          untouched. Leave unset and `claudeOverlay.merged` falls back
          to `claudeHooks` verbatim.
        '';
      };

      merged = lib.mkOption {
        type = lib.types.package;
        readOnly = true;
        description = ''
          The option to wire as Claude Code's `--settings` overlay.
          `claudeOverlay.base` with hookyard's entries merged in, or
          `claudeHooks` when `base` is unset (wiring `claudeHooks` here
          instead would silently drop the rest of the overlay). Defined
          unconditionally — including with `enable = false` or an empty
          `manifests` — because the consumer's `claude` wrapper interpolates
          this on every evaluation, whether hookyard is enabled or not; a
          read-only option with no definition in that state throws, and the
          failure would land in the consumer's module rather than here.
          `enable = false` therefore yields `base` verbatim, not a missing
          option — turning hookyard off must leave a working Claude Code.
        '';
      };
    };

    # No default: evalOptionValue prepends a default to the definition list
    # before the readOnly arity check runs, so a default here plus the
    # `config` definition below would throw "read-only, set multiple times".
    # This is how nix/checks/hm-module.nix reaches the exact string the
    # activation runs — a `let` binding inside this file isn't visible to a
    # check outside it. Keep the name in sync with that check.
    installCommand = lib.mkOption {
      type = lib.types.str;
      internal = true;
      readOnly = true;
      description = "The exact command home.activation.hookyardInstall runs. Read-only.";
    };

    # Same reason as installCommand above: nix/checks/hm-module.nix cannot
    # see a `let` binding inside this file. Keep the name in sync with that
    # check.
    validatedManifestPaths = lib.mkOption {
      type = lib.types.listOf lib.types.str;
      internal = true;
      readOnly = true;
      description = "The validated manifest copies installCommand is handed. Read-only.";
    };
  };

  # `claudeHooks` and `claudeOverlay.merged` sit outside `mkIf cfg.enable`
  # Unlike `installCommand`, which only activation ever reads and only
  # when hookyard is enabled, these two are read by the consumer's `claude`
  # wrapper on every evaluation regardless of `cfg.enable`. Everything else
  # keeps the shape it had — gated on `cfg.enable`, because nothing reads it
  # otherwise.
  config = lib.mkMerge [
    {
      programs.hookyard.claudeHooks = claudeHooksDrv;
      programs.hookyard.claudeOverlay.merged = claudeOverlayMergedDrv;
    }

    (lib.mkIf cfg.enable {
      # §9.1: `installCommand` invokes `${cfg.package}/bin/hookyard` directly
      # (a store path, not the router symlink), so that store path has to
      # actually exist on the system for activation to run it at all — this
      # is what puts hookyard on `home.packages`, independent of the router
      # path emitted via --router-path. §10's first-deployment failure is
      # precisely config wired without the binary installed.
      home.packages = [cfg.package];

      assertions = [
        {
          assertion = lib.hasPrefix "/" cfg.stateDir;
          message = "programs.hookyard.stateDir must be an absolute path, got ${cfg.stateDir}";
        }
        {
          # An empty list renders zero --pi-settings flags, which `hookyard
          # install` cannot tell apart from the flag never being passed at
          # all — it falls back to the single default dir instead of
          # installing nowhere, and the witness (recording the empty list
          # verbatim) then permanently disagrees with the receipt (recording
          # the fallback), so doctor's generation check fails forever with a
          # "re-run home-manager switch" fix that can never resolve it.
          # Refusing here, at eval time, is cheaper than that footgun.
          assertion = cfg.piSettings != [];
          message = "programs.hookyard.piSettings must name at least one settings.json; hookyard has no way to represent installing into none.";
        }
      ];

      programs.hookyard.installCommand = installCommand;
      programs.hookyard.validatedManifestPaths = validatedManifestPaths;

      # Ordered after writeBoundary per the task, and after installPackages
      # because writeBoundary alone lets this activation entry run before
      # cfg.package's store path exists to exec — home-manager's own comment
      # on installPackages gives this exact reason, and dconf, xfconf and
      # vicinae all depend on it the same way. `run` is home-manager's own
      # wrapper, so `home-manager switch -n` does not install for real.
      home.activation.hookyardInstall = lib.hm.dag.entryAfter ["writeBoundary" "installPackages"] ''
        run ${installCommand}
      '';

      # Generation witness: `doctor` compares this against
      # `<stateDir>/install.json`, which `hookyard install` writes with the
      # same shape — Go's `internal/installstate.Identity`. Do not rename any
      # of these fields; they are a cross-language contract.
      #
      # `xdg.configFile`, not `home.file`: it follows `config.xdg.configHome`,
      # which is the path `doctor.DefaultPaths` resolves at run time. And
      # `stateDir` is carried as a field *inside* the file rather than as
      # part of the file's location, because `home.file` keys are
      # `$HOME`-relative while `stateDir` is a free absolute `types.str` —
      # deriving the location from `stateDir` would be unsatisfiable for an
      # operator whose state lives outside `$HOME`, and that operator would
      # silently lose the whole detection layer.
      #
      # The placement is the mechanism, not an incidental detail:
      # home-manager writes this at `linkGeneration` (line 297 of a real
      # generation's activate script), before `installPackages` (455) and
      # before `hookyardInstall` (594). That ordering is the entire reason the
      # witness can see the case where `install` was never reached at all — a
      # file `install` wrote could never report its own absence.
      #
      # This whole block is `mkIf cfg.enable`, so turning hookyard off leaves
      # no witness and `doctor` reports Unknown rather than a false Fail.
      xdg.configFile."hookyard/generation.json".text = builtins.toJSON {
        schema = 3;
        manifests = validatedManifestPaths;
        # `inherit` keeps the attribute names, which is what matters here:
        # every one of them is a JSON key installstate.Identity decodes.
        inherit routerPath;
        inherit (cfg) stateDir codexConfig cursorHooks agyHooks grokHooks piSettings;
        hookyard = "${cfg.package}/bin/hookyard";
      };
    })
  ];
}
