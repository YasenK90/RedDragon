import packageJson from "../../package.json";

const currentYear = new Date().getFullYear();

export const APP_CONFIG = {
  name: "RedDragon",
  version: packageJson.version,
  copyright: `© ${currentYear}, RedDragon — based on ARTEX (AGPL-3.0).`,
  meta: {
    title: "RedDragon — Autonomous AI Penetration Testing Platform",
    description: "Autonomous AI penetration testing: ARTEX's dual-graph architecture with RedDragon reporting, knowledge and provider improvements",
  },
};
