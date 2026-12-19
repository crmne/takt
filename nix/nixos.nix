# Takt for the whole machine, as `takt setup` installs it on Linux: a `takt` account, the marker
# /etc/takt/system.json that every takt on the machine reads, and the coordinator and worker as system
# services. The CLI of each user in `settings.users` reaches the coordinator through its socket.
self: {
  config,
  lib,
  pkgs,
  ...
}: let
  inherit (lib) mkEnableOption mkIf mkOption types;
  cfg = config.services.takt;
  account = "takt";
  home = "/var/lib/takt";
  uid = toString config.users.users.${account}.uid;
  program = lib.getExe cfg.package;
  exitRemoved = 78;
  marker = (pkgs.formats.json {}).generate "takt-system.json" (cfg.settings
    // {
      inherit account home;
      bin = "${home}/bin";
      # Names the program the services and `takt system` commands run.
      packaged = program;
    });
  # The services run in the account's user manager context, as takt's own units do (sysinstall/units.go).
  serviceEnv = {
    HOME = home;
    XDG_RUNTIME_DIR = "/run/user/${uid}";
    DBUS_SESSION_BUS_ADDRESS = "unix:path=/run/user/${uid}/bus";
  };
  people = lib.filter (u: u != "root") cfg.settings.users;
  firewallPort = address: lib.toInt (lib.last (lib.splitString ":" address));
in {
  options.services.takt = {
    enable = mkEnableOption "the takt CLI and its machine-wide install marker";
    package = mkOption {
      type = types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.takt;
      defaultText = lib.literalExpression "takt.packages.\${system}.takt";
      description = "The takt package.";
    };
    settings = mkOption {
      description = "Rendered into /etc/takt/system.json, the machine-wide install marker. `account`, `home`, `bin` and `packaged` are set by the module.";
      default = {};
      type = types.submodule {
        freeformType = (pkgs.formats.json {}).type;
        options = {
          state = mkOption {
            type = types.str;
            default = "${home}/state";
            description = "State directory: the coordinator's database, job logs, socket and the worker's key.";
          };
          cache = mkOption {
            type = types.str;
            default = "/var/cache/takt";
            description = "Cache directory: images, build caches, job checkouts and VM images.";
          };
          users = mkOption {
            type = types.listOf types.str;
            default = [];
            description = "People who use Takt here. They join the takt group and may reach the coordinator's socket.";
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
    coordinator = {
      enable = mkEnableOption "the Takt coordinator (`takt serve`)";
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
      openFirewall = mkOption {
        type = types.bool;
        default = false;
        description = "Open the link port, and the dashboard port when it is not on loopback.";
      };
    };
    worker = {
      enable = mkEnableOption "the Takt worker (`takt worker serve`). Join it once, as root, with the URL, pin and token from the line `takt join-command` prints: `sudo takt worker join --url URL --pin PIN --token-file FILE`";
      path = mkOption {
        type = types.listOf types.package;
        default = with pkgs; [git docker-client bubblewrap];
        defaultText = lib.literalExpression "with pkgs; [git docker-client bubblewrap]";
        description = "Programs on the worker's PATH. Container jobs also need a Docker API on /run/docker.sock: `virtualisation.docker`, or Podman with `virtualisation.podman.dockerSocket.enable`. The module adds the takt user to the matching group. Keep `docker-client` with Podman: takt's `docker info` probe fails with Podman's own `docker` command.";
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
      environment.etc."takt/system.json".source = marker;
      environment.etc."takt/devcontainer.json" = mkIf (cfg.devcontainer != null) {
        source = (pkgs.formats.json {}).generate "takt-devcontainer.json" cfg.devcontainer;
      };

      # A fixed id: the services' environment names the account's runtime directory, /run/user/<uid>.
      users.groups.${account}.gid = lib.mkDefault 975;
      users.users = lib.mkMerge ([
          {
            ${account} = {
              isSystemUser = true;
              uid = lib.mkDefault 975;
              group = account;
              inherit home;
              # Jobs' scopes live in the account's user manager, which must run without a login.
              linger = true;
              extraGroups =
                lib.optional config.virtualisation.docker.enable "docker"
                ++ lib.optional config.virtualisation.podman.dockerSocket.enable "podman";
            };
          }
        ]
        ++ map (name: {${name}.extraGroups = [account];}) cfg.settings.users);

      # Modes as takt's installer sets them: a person's CLI finds the socket and database by name only.
      systemd.tmpfiles.settings.takt = {
        ${home}.d = {
          user = account;
          group = account;
          mode = "0711";
        };
        ${cfg.settings.state}.d = {
          user = account;
          group = account;
          mode = "0711";
        };
        ${cfg.settings.cache}.d = {
          user = account;
          group = account;
          mode = "0750";
        };
      };

      # As sysinstall.PolkitRule, for the named people only: they may start, stop and restart Takt's services.
      # Without polkit, NixOS installs no rules.
      security.polkit.enable = mkIf (people != []) (lib.mkDefault true);
      security.polkit.extraConfig = mkIf (people != []) ''
        polkit.addRule(function(action, subject) {
            if (action.id == "org.freedesktop.systemd1.manage-units" &&
                ${builtins.toJSON people}.indexOf(subject.user) >= 0) {
                var unit = action.lookup("unit"), verb = action.lookup("verb");
                if ((unit == "takt.service" || unit == "takt-worker.service") &&
                    (verb == "start" || verb == "stop" || verb == "restart")) {
                    return polkit.Result.YES;
                }
            }
        });
      '';

      # Takt's services yield CPU and IO to everything else on the machine.
      systemd.slices.takt = {
        description = "Takt's services";
        sliceConfig = {
          CPUWeight = 50;
          IOWeight = 50;
        };
      };
    }

    (mkIf cfg.coordinator.enable {
      systemd.services.takt = {
        description = "Takt coordinator: places the fleet's jobs";
        # A running takt keeps the marker it read at start.
        restartTriggers = [marker];
        documentation = ["https://takt.now/how-it-works/"];
        after = ["network-online.target"];
        wants = ["network-online.target"];
        wantedBy = ["multi-user.target"];
        environment = serviceEnv;
        path = [pkgs.git];
        serviceConfig = {
          User = account;
          Group = account;
          ExecStart = "${program} serve --web=${cfg.coordinator.web} --link=${cfg.coordinator.link}";
          Restart = "on-failure";
          RestartSec = 3;
          # Another coordinator already runs for this machine's fleet.
          RestartPreventExitStatus = exitRemoved;
          Slice = "takt.slice";
        };
      };
      networking.firewall.allowedTCPPorts = mkIf cfg.coordinator.openFirewall (
        lib.optional (cfg.coordinator.link != "") (firewallPort cfg.coordinator.link)
        ++ lib.optional (cfg.coordinator.web != "" && !lib.hasPrefix "127.0.0.1:" cfg.coordinator.web) (firewallPort cfg.coordinator.web)
      );
    })

    (mkIf cfg.worker.enable {
      # --here jobs run as the person whose checkout they work in (sysinstall.SudoersRule).
      security.sudo.extraRules = mkIf (people != []) [
        {
          users = [account];
          runAs = lib.concatStringsSep "," people;
          commands = [
            {
              command = "ALL";
              options = ["NOPASSWD"];
            }
          ];
        }
      ];
      # Interactive mode (worker.ContainersSliceUnit, worker.PolkitRule): container jobs start in this
      # slice, and the worker may lower its weights and stop a --here job's slices in it.
      systemd.slices.takt-containers = {
        description = "Takt's container jobs";
        before = ["slices.target"];
        wantedBy = ["multi-user.target"];
        sliceConfig = {
          CPUAccounting = true;
          IOAccounting = true;
          MemoryAccounting = true;
          CPUWeight = 100;
          IOWeight = 100;
          ManagedOOMMemoryPressure = "kill";
          ManagedOOMMemoryPressureLimit = "60%";
          ManagedOOMMemoryPressureDurationSec = "20s";
        };
      };
      # Without polkit, NixOS installs no rules and the worker can't set the slice's weights.
      security.polkit.enable = lib.mkDefault true;
      security.polkit.extraConfig = ''
        polkit.addRule(function(action, subject) {
            if (action.id == "org.freedesktop.systemd1.manage-units") {
                var unit = action.lookup("unit"), verb = action.lookup("verb");
                if (subject.user == "${account}" && unit == "takt-containers.slice" && verb == "set-property") {
                    return polkit.Result.YES;
                }
                if ((subject.user == "${account}" || subject.isInGroup("${account}")) &&
                    /^takt-containers-[A-Za-z0-9_.]+\.slice$/.test(unit) && verb == "stop") {
                    return polkit.Result.YES;
                }
            }
        });
      '';
      systemd.services.takt-worker = {
        description = "Takt worker: runs the jobs the coordinator sends";
        restartTriggers = [marker];
        documentation = ["https://takt.now/how-it-works/"];
        after = ["network-online.target" "user@${uid}.service"];
        wants = ["network-online.target" "user@${uid}.service"];
        wantedBy = ["multi-user.target"];
        environment = serviceEnv;
        # /run/wrappers holds sudo, which --here jobs run through.
        path = cfg.worker.path ++ [pkgs.systemd "/run/wrappers"];
        serviceConfig = {
          User = account;
          Group = account;
          # As root (+), never holding the start up (-): after a removal, take the coordinator's
          # tunnel key out of the people's authorized_keys. takt system repair does this and more,
          # but the rest of what it writes (the sudo rule, the slices, the containers' polkit rule) is this module's.
          ExecStartPre = "-+${program} system finish-leaving";
          ExecStart = "${program} worker serve";
          Restart = "always";
          RestartSec = 3;
          # Removed from its fleet, or never joined: stays stopped until it joins.
          RestartPreventExitStatus = exitRemoved;
          SuccessExitStatus = exitRemoved;
          Slice = "takt.slice";
        };
      };
    })
  ]);
}
