# Takt on a Mac, as `takt setup` installs it there by default: LaunchAgents that start at login,
# because macOS VMs (Tart) run only from a logged-in session. nix-darwin installs user agents for
# system.primaryUser only, so they run for that user, whose Library holds the state and cache
# unless `settings` moves them.
#
# With `wholeMachine.enable`, as `takt setup --whole-machine` installs it instead: a hidden `takt`
# account, the marker /etc/takt/system.json that every takt on the Mac reads, and LaunchDaemons
# that start at boot with nobody logged in. Such a Mac runs Linux container jobs only.
self: {
  config,
  lib,
  pkgs,
  ...
}: let
  inherit (lib) mkEnableOption mkIf mkOption types;
  cfg = config.services.takt;
  whole = cfg.wholeMachine.enable;
  user = config.system.primaryUser;
  program = lib.getExe cfg.package;
  # The per-user install.
  env =
    lib.optionalAttrs (cfg.settings.state != null) {TAKT_STATE_DIR = cfg.settings.state;}
    // lib.optionalAttrs (cfg.settings.cache != null) {TAKT_CACHE_DIR = cfg.settings.cache;};
  log = name: "${cfg.home}/Library/Logs/takt-${name}.log";
  agent = name: path: serviceConfig: {
    # The worker runs macOS tools (ps, sysctl, launchctl) and native jobs use the system's PATH.
    path = path ++ [config.environment.systemPath];
    environment = env;
    serviceConfig =
      {
        RunAtLoad = true;
        ProcessType = "Background";
        StandardOutPath = log name;
        StandardErrorPath = log name;
      }
      // serviceConfig;
  };
  # The whole-machine install, in paths.SystemLayout("darwin")'s places unless `settings` moves them.
  account = "takt";
  sysHome = "/var/db/takt";
  sysState =
    if cfg.settings.state != null
    then cfg.settings.state
    else "${sysHome}/state";
  sysCache =
    if cfg.settings.cache != null
    then cfg.settings.cache
    else "/Library/Caches/takt";
  people = lib.filter (u: u != "root") cfg.wholeMachine.users;
  marker = (pkgs.formats.json {}).generate "takt-system.json" {
    inherit account;
    home = sysHome;
    state = sysState;
    cache = sysCache;
    bin = "${sysHome}/bin";
    users = people;
    # Names the program the services and `takt system` commands run.
    packaged = program;
  };
  # As sysinstall.DaemonPlist: the labels are takt's own, so a join as root (sysinstall.StartWorker)
  # bootstraps this module's /Library/LaunchDaemons/<label>.plist.
  daemon = label: logName: path: serviceConfig: {
    path = path ++ [config.environment.systemPath];
    environment.HOME = sysHome;
    serviceConfig =
      {
        Label = label;
        UserName = account;
        GroupName = account;
        InitGroups = true;
        RunAtLoad = true;
        ThrottleInterval = 5;
        ProcessType = "Standard";
        WorkingDirectory = sysHome;
        StandardOutPath = "${sysState}/${logName}";
        StandardErrorPath = "${sysState}/${logName}";
      }
      // serviceConfig;
  };
  # Status 78: another coordinator already runs for this fleet. It stays stopped.
  serveArgs = ["/bin/sh" "-c" ''"$0" serve "$@"; s=$?; [ "$s" -eq 78 ] && exit 0; exit "$s"'' program "--web=${cfg.coordinator.web}" "--link=${cfg.coordinator.link}"];
in {
  options.services.takt = {
    enable = mkEnableOption "the takt CLI";
    package = mkOption {
      type = types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.takt;
      defaultText = lib.literalExpression "takt.packages.\${system}.takt";
      description = "The takt package.";
    };
    home = mkOption {
      type = types.str;
      default = let
        h = config.users.users.${user}.home or null;
      in
        if h != null
        then h
        else "/Users/${user}";
      defaultText = lib.literalExpression "config.users.users.\${config.system.primaryUser}.home, else \"/Users/\${config.system.primaryUser}\"";
      description = "`system.primaryUser`'s home: its Library holds the worker's credential and the agents' logs. Unused with `wholeMachine`.";
    };
    settings = mkOption {
      description = "Where Takt keeps its files. Per user, they are passed to the agents as TAKT_STATE_DIR and TAKT_CACHE_DIR, and null keeps takt's own default in ~/Library; set the same variables in your shell when you change them, so the CLI finds the coordinator. With `wholeMachine`, they go into /etc/takt/system.json, and null means /var/db/takt/state and /Library/Caches/takt.";
      default = {};
      type = types.submodule {
        options = {
          state = mkOption {
            type = types.nullOr types.str;
            default = null;
            description = "State directory: the coordinator's database, job logs, socket and the worker's key.";
          };
          cache = mkOption {
            type = types.nullOr types.str;
            default = null;
            description = "Cache directory: images, build caches, job checkouts and VM images.";
          };
        };
      };
    };
    devcontainer = mkOption {
      type = types.nullOr (pkgs.formats.json {}).type;
      default = null;
      example = lib.literalExpression ''
        {
          image = "nixos/nix:2.36.1";
          containerEnv.NIX_CONFIG = "experimental-features = nix-command flakes";
        }
      '';
      description = "Written to /etc/takt/devcontainer.json: the image jobs run in when their project has no takt.yml image, devcontainer or Dockerfile. It must name an image; a build context outside the project never ships with the job.";
    };
    wholeMachine = {
      enable = mkEnableOption "Takt for the whole Mac: a hidden `takt` account and LaunchDaemons that start at boot with nobody logged in. macOS VMs need a login session, so such a Mac runs Linux container jobs only. Join its worker as root: `sudo takt worker join --url URL --pin PIN --token-file FILE`";
      users = mkOption {
        type = types.listOf types.str;
        default = [user];
        defaultText = lib.literalExpression "[config.system.primaryUser]";
        description = "People who use Takt here. They join the takt group (from their next login) and may reach the coordinator's socket.";
      };
      uid = mkOption {
        type = types.int;
        example = 399;
        # macOS's own hidden accounts take ids in this range (300 is _aonsensed), and they differ by release.
        description = "The takt account's user and group id, free as both on this Mac: check with `dscl . -list /Users UniqueID` and `dscl . -list /Groups PrimaryGroupID`. takt's own installer picks one between 200 and 400.";
      };
    };
    coordinator = {
      enable = mkEnableOption "the Takt coordinator (`takt serve`) as a LaunchAgent, or a LaunchDaemon with `wholeMachine`";
      web = mkOption {
        type = types.str;
        default = "127.0.0.1:7742";
        description = "Dashboard address. Empty turns it off; 0.0.0.0:7742 shares it.";
      };
      link = mkOption {
        type = types.str;
        default = ":7743";
        description = "Address workers dial in to and fetch the installer from. Empty turns it off.";
      };
    };
    worker = {
      enable = mkEnableOption "the Takt worker (`takt worker serve`) as a LaunchAgent, or a LaunchDaemon with `wholeMachine`. Per user, join it once, as `system.primaryUser`, in a shell started after activation (it needs TAKT_EXTERNAL_SERVICE), with the URL, pin and token from the line `takt join-command` prints: `takt worker join --url URL --pin PIN --token-file FILE`. TAKT_EXTERNAL_SERVICE keeps the join from installing a second agent";
      path = mkOption {
        type = types.listOf types.package;
        default = with pkgs; [git tart];
        defaultText = lib.literalExpression "with pkgs; [git tart]";
        description = "Programs on the worker's PATH. Tart (unfree) runs the Linux VM for container jobs and macOS VMs.";
      };
    };
  };

  config = mkIf cfg.enable (lib.mkMerge [
    {
      # The runtime reader unmarshals devcontainer.json and returns that error instead of falling
      # back (internal/container/detect.go), so only the shape it reads may be written.
      assertions = [
        (let
          dc = cfg.devcontainer;
          has = k: builtins.hasAttr k dc;
          absent = k: !(has k) || dc.${k} == null;
          strings = ["context" "service" "remoteUser" "containerUser"];
          stringLists = ["runArgs" "runServices"];
          stringMaps = ["containerEnv" "remoteEnv"];
        in {
          assertion =
            dc
            == null
            || (
              builtins.isAttrs dc
              && builtins.isString (dc.image or null)
              && dc.image != ""
              # null is how the reader sees an absent build or dockerFile.
              && (dc.build or null) == null
              && (let v = dc.dockerFile or null; in v == null || v == "")
              && !(has "dockerComposeFile")
              && lib.all (k: absent k || builtins.isString dc.${k}) strings
              && lib.all (k: absent k || (builtins.isList dc.${k} && lib.all builtins.isString dc.${k})) stringLists
              && lib.all (k: absent k || (builtins.isAttrs dc.${k} && lib.all builtins.isString (builtins.attrValues dc.${k}))) stringMaps
              && (let v = dc.hostRequirements or null; in v == null || builtins.isAttrs v)
            );
          message = "services.takt.devcontainer must be null or an attribute set with a non-empty image, no build, dockerFile or dockerComposeFile, and only strings, string lists and string maps for its other settings.";
        })
      ];
      environment.systemPackages = [cfg.package];
      environment.etc."takt/devcontainer.json" = mkIf (cfg.devcontainer != null) {
        source = (pkgs.formats.json {}).generate "takt-devcontainer.json" cfg.devcontainer;
      };
    }

    (mkIf (!whole) {
      # A join stores the credential and restarts this module's agent (its nix-darwin label) instead of installing its own.
      environment.variables = mkIf cfg.worker.enable {TAKT_EXTERNAL_SERVICE = config.launchd.user.agents.takt-worker.serviceConfig.Label;};
      launchd.user.agents = lib.mkMerge [
        (mkIf cfg.coordinator.enable {
          takt-coordinator = agent "coordinator" [pkgs.git] {
            ProgramArguments = serveArgs;
            KeepAlive.SuccessfulExit = false;
          };
        })
        (mkIf cfg.worker.enable {
          takt-worker =
            lib.recursiveUpdate (agent "worker" cfg.worker.path {
              ProgramArguments = [program "worker" "serve"];
              # Runs while the user's credential exists: a join starts it, a removal (which deletes it) stops it.
              KeepAlive.PathState."${cfg.home}/Library/Application Support/takt/worker.json" = true;
            }) {
              # A revocation, which the worker itself runs, then leaves this agent in place.
              environment.TAKT_EXTERNAL_SERVICE = config.launchd.user.agents.takt-worker.serviceConfig.Label;
            };
        })
      ];
    })

    (mkIf whole {
      environment.etc."takt/system.json".source = marker;
      users.knownUsers = [account];
      users.knownGroups = [account];
      users.users.${account} = {
        inherit (cfg.wholeMachine) uid;
        gid = cfg.wholeMachine.uid;
        home = sysHome;
        createHome = false;
        shell = "/usr/bin/false";
        isHidden = true;
        description = "Takt jobs";
      };
      users.groups.${account} = {
        gid = cfg.wholeMachine.uid;
        members = people;
        description = "Takt";
      };
      # Modes as takt's installer sets them (sysinstall.Install): a person's CLI finds the socket and database by name only.
      # After the account exists and before launchd loads the daemons, whose logs go in the state folder.
      system.activationScripts.users.text = lib.mkAfter ''
        install -d -m 0711 -o ${account} -g ${account} ${lib.escapeShellArg sysHome} ${lib.escapeShellArg sysState}
        install -d -m 0750 -o ${account} -g ${account} ${lib.escapeShellArg sysCache}
        install -d -m 2775 -o ${account} -g ${account} ${lib.escapeShellArg "${sysHome}/builds"}
      '';
      # As sysinstall.SudoersRule(account, users, true): the worker runs --here jobs as the person whose checkout they use.
      environment.etc."sudoers.d/takt".text =
        "Defaults:${account} !requiretty\n"
        + lib.optionalString (people != []) "${account} ALL=(${lib.concatStringsSep "," people}) NOPASSWD: ALL\n";
      launchd.daemons = lib.mkMerge [
        (mkIf cfg.coordinator.enable {
          takt-coordinator = daemon "now.takt.coordinator" "coordinator.log" [pkgs.git] {
            ProgramArguments = serveArgs;
            KeepAlive.SuccessfulExit = false;
          };
        })
        (mkIf cfg.worker.enable {
          takt-worker = daemon "now.takt.worker" "worker.log" cfg.worker.path {
            ProgramArguments = [program "worker" "serve"];
            # Runs while the machine's credential exists: a join starts it, a removal (which deletes it) stops it.
            KeepAlive.PathState."${sysState}/worker.json" = true;
          };
        })
      ];
    })
  ]);
}
