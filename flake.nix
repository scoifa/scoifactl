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
            version = "0.3.0-dev";
            src = lib.fileset.toSource {
              root = ./.;
              fileset = lib.fileset.unions [
                ./cmd
                ./completions
                ./internal
                ./go.mod
                ./go.sum
              ];
            };
            vendorHash = "sha256-PnqSiJ4edTTi6Rv3hZ89yQ4UPDdsdOyK/fJk+fgFmIQ=";
            subPackages = [ "cmd/scoifactl" ];
            nativeBuildInputs = [ pkgs.installShellFiles ];
            postInstall = ''
              installShellCompletion --bash --name scoifactl completions/scoifactl.bash
            '';
            ldflags = lib.optional (self ? rev) "-X=main.releaseRevision=${self.rev}";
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
