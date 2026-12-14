{
  description = "Command-line toolkit for SCOIFA infrastructure";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-26.11";

  outputs =
    { self, nixpkgs }:
    let
      inherit (nixpkgs) lib;
      systems = [
        "x86_64-linux"
        "aarch64-linux"
      ];
      forSystems = lib.genAttrs systems;
    in
    {
      packages = forSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = self.packages.${system}.scoifactl;
          scoifactl = pkgs.buildGo126Module {
            pname = "scoifactl";
            version = "0.2.0";
            src = lib.fileset.toSource {
              root = ./.;
              fileset = lib.fileset.unions [
                ./cmd
                ./internal
                ./go.mod
                ./go.sum
              ];
            };
            vendorHash = "sha256-QmZ50YKBqVJzBjeczf/Sy1VRhNcS9fHaqOZZKx2RB0o=";
            subPackages = [ "cmd/scoifactl" ];
            env.CGO_ENABLED = "0";
            meta = {
              description = "Provision, diagnose, and operate SCOIFA infrastructure";
              license = lib.licenses.mit;
              mainProgram = "scoifactl";
            };
          };
        }
      );

      devShells = forSystems (
        system:
        let
          pkgs = nixpkgs.legacyPackages.${system};
        in
        {
          default = pkgs.mkShell {
            packages = [ pkgs.go_1_26 ];
            GOTOOLCHAIN = "local";
          };
        }
      );

      formatter = forSystems (system: nixpkgs.legacyPackages.${system}.nixfmt-tree);
    };
}
