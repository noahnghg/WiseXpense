import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  // Plain files in out/: the Go server hosts the private app, and Vercel the
  // public showcase. Neither needs a Node server.
  output: "export",
};

export default nextConfig;
