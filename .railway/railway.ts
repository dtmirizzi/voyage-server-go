// Railway Infrastructure as Code — the Go server's slice.
//
// This repository and voyage-monorepo are separate repos, so each owns a named
// partial. Apply with:
//
//   railway login && railway link
//   railway config plan      # preview
//   railway config apply
//
// Requires `npm install railway` (the CLI evaluates this file).
//
// NOTE: TCP proxies are NOT expressible in IaC. The login and channel proxies are
// created once by hand/CLI, and their addresses are `preserve()`d below:
//
//   railway tcp-proxy create --service voyage-go --port 8485   # login
//   railway tcp-proxy create --service voyage-go --port 7585   # channel
//
import { bucket, defineRailway, github, mysql, preserve, project, service, volume } from "railway/iac";

export const partial = "goserver";

export default defineRailway(() => {
  const db = mysql("mysql");

  // Shared by every service; the game servers only read from it.
  const assets = bucket("assets", {
    region: "iad",
    corsRules: [{ origins: ["*"], methods: ["GET", "HEAD"], maxAgeSeconds: 3600 }],
  });

  const gameData = volume("go-assets", { region: "us-west2", sizeMB: 1024 });

  const go = service("voyage-go", {
    source: github("dtmirizzi/voyage-server-go", { branch: "main" }),
    build: {
      builder: "DOCKERFILE",
      dockerfilePath: "Dockerfile.railway",
    },
    // The login->channel handoff is in-process; a second replica breaks logins.
    replicas: 1,
    volumeMounts: { "/assets": gameData },
    env: {
      // The server parses go-sql-driver form (user:pass@tcp(host:port)/db), not the
      // mysql:// URL that db.env.DATABASE_URL yields, so this is set once by hand —
      // or patch the server to accept MYSQL_URL and use db.env.DATABASE_URL here.
      VOYAGE_DB: preserve(),
      VOYAGE_ADMIN_PASSWORD: { generator: "${{secret(48)}}", isSealed: true },

      ASSETS_PATH: "/assets",
      PACK_KEY: "packs/voyage-server-assets.tgz",

      // Bucket credentials come from the bucket's Credentials tab ("Add to Service").
      AWS_ENDPOINT_URL: preserve(),
      AWS_S3_BUCKET_NAME: preserve(),
      AWS_ACCESS_KEY_ID: preserve(),
      AWS_SECRET_ACCESS_KEY: preserve(),

      // Railway's HTTP domain routes to PORT; the admin listens on it.
      PORT: "8586",
      ADMIN_PORT: "8586",

      // From the channel TCP proxy (below). Not derivable from the service.
      VOYAGE_HOST: preserve(),
      VOYAGE_CHANNEL_ADVERTISE_PORT: preserve(),
    },
  });

  return project("voyage", {
    resources: [go, gameData, db, assets],
  });
});
