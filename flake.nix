{
  description = "Takt, the job scheduler for coding agents: its release build, NixOS and nix-darwin modules, and a devshell";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = {
    self,
    nixpkgs,
  }: let
    systems = ["x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin"];
    forAll = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
  in {
    packages = forAll (pkgs: rec {
      takt = pkgs.callPackage ./nix/package.nix {};
      takt-builds = pkgs.callPackage ./nix/builds.nix {};
      default = takt;
    });

    nixosModules = rec {
      takt = import ./nix/nixos.nix self;
      default = takt;
    };

    darwinModules = rec {
      takt = import ./nix/darwin.nix self;
      default = takt;
    };

    devShells = forAll (pkgs: {
      default = pkgs.mkShell {
        # script/check runs gofmt, go vet and go test; tests that touch containers need Docker.
        # go.mod names the toolchain, which Go fetches when this one is older.
        packages = with pkgs; [go gopls gotools git docker-client] ++ lib.optional stdenv.hostPlatform.isLinux bubblewrap;
        env.CGO_ENABLED = "0";
      };
    });

    formatter = forAll (pkgs: pkgs.alejandra);
  };
}
