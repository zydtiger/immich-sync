{
  description = "Invariant-enforcing Apple Photos export and Immich upload orchestrator";

  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs/nixpkgs-unstable";
  };

  outputs =
    { self, nixpkgs }:
    let
      lib = nixpkgs.lib;
      systems = [
        "aarch64-darwin"
        "x86_64-darwin"
      ];
      forAllSystems = f: lib.genAttrs systems (system: f system (import nixpkgs { inherit system; }));
    in
    {
      packages = forAllSystems (
        _system: pkgs:
        let
          immich-sync = pkgs.buildGoModule {
            pname = "immich-sync";
            version = "0.1.0";

            src = lib.fileset.toSource {
              root = ./.;
              fileset = lib.fileset.unions [
                ./go.mod
                ./cmd
                ./internal
                ./LICENSE
                ./README.md
              ];
            };

            vendorHash = null;
            subPackages = [ "cmd/immich-sync" ];

            env.CGO_ENABLED = 0;
            ldflags = [
              "-s"
              "-w"
            ];

            postInstall = ''
              install -Dm644 LICENSE "$out/share/licenses/immich-sync/LICENSE"
              install -Dm644 README.md "$out/share/doc/immich-sync/README.md"
            '';

            doInstallCheck = true;
            installCheckPhase = ''
              runHook preInstallCheck
              "$out/bin/immich-sync" --help >/dev/null 2>&1
              runHook postInstallCheck
            '';

            meta = {
              description = "Invariant-enforcing Apple Photos export and Immich upload orchestrator";
              homepage = "https://github.com/zydtiger/immich-sync";
              license = lib.licenses.mit;
              platforms = systems;
              mainProgram = "immich-sync";
            };
          };
        in
        {
          inherit immich-sync;
          default = immich-sync;
        }
      );

      checks = forAllSystems (
        system: _pkgs: {
          default = self.packages.${system}.default;
        }
      );
    };
}
