import fs from "node:fs";
import path from "node:path";

import { render, screen } from "@testing-library/react";

import {
  asciiPalette,
  lamp,
  train,
  wordmark,
  type AsciiSprite,
} from "@/lib/ascii-art/art.generated";

import { AsciiArt } from "./ascii-art";

function rowsOf(sprite: AsciiSprite): string[] {
  return sprite.rows.map((row) => row.map(([text]) => text).join(""));
}

describe("AsciiArt", () => {
  it("draws every glyph in its place", () => {
    const { container } = render(<AsciiArt sprite={wordmark} />);
    const pre = container.querySelector("pre");

    expect(pre?.textContent).toBe(rowsOf(wordmark).join("\n"));
    expect(pre?.textContent?.split("\n")).toHaveLength(8);
    expect(pre?.textContent?.split("\n")[7]).toBe(" ####   ##  ##   ####   ### ##  ##");
  });

  it("paints each run with its palette colour", () => {
    const { container } = render(<AsciiArt sprite={wordmark} />);
    const spans = Array.from(container.querySelectorAll("span"));

    expect(spans.length).toBeGreaterThan(0);
    for (const span of spans) {
      expect(span.className).toMatch(/^ascii-(lamp-green|cyan|blue|violet)$/);
    }
    // The first glyphs of the wordmark are the top of the l, in brand green.
    expect(spans[0].textContent).toBe("##");
    expect(spans[0]).toHaveClass("ascii-lamp-green");
  });

  it("escapes what it draws", () => {
    const sprite: AsciiSprite = { width: 9, rows: [[["<b>&</b>", "steel"], [" <i>", ""]]] };
    const { container } = render(<AsciiArt sprite={sprite} />);

    expect(container.querySelector("b, i")).toBeNull();
    expect(container.querySelector("pre")?.textContent).toBe("<b>&</b> <i>");
  });

  it("marks a lit cell", () => {
    const lit: AsciiSprite = { width: 5, rows: [[["(@@@)", "lamp-red", true]]] };
    const { container } = render(<AsciiArt sprite={lit} />);

    const cell = container.querySelector("span.ascii-lit");
    expect(cell?.textContent).toBe("(@@@)");
    expect(cell).toHaveClass("ascii-lamp-red");
  });

  it("is hidden from screen readers unless it is given a label", () => {
    const { container, rerender } = render(<AsciiArt sprite={train} />);
    expect(container.querySelector("pre")).toHaveAttribute("aria-hidden", "true");
    expect(screen.queryByRole("img")).toBeNull();

    rerender(<AsciiArt sprite={train} label="A locomotive" />);
    expect(screen.getByRole("img", { name: "A locomotive" })).not.toHaveAttribute("aria-hidden");
  });

  it("keeps the caller's classes", () => {
    const { container } = render(<AsciiArt sprite={lamp} className="text-xs" />);
    expect(container.querySelector("pre")).toHaveClass("ascii-art", "text-xs");
  });
});

describe("the generated art", () => {
  it("is 7-bit ASCII, and no row is wider than the drawing says", () => {
    for (const sprite of [wordmark, train, lamp]) {
      for (const row of rowsOf(sprite)) {
        expect(row).toMatch(/^[\x20-\x7e]*$/);
        expect(row.length).toBeLessThanOrEqual(sprite.width);
      }
    }
  });

  it("keeps its grid inside centred text and beside font-size utilities", () => {
    const css = fs.readFileSync(path.join(__dirname, "../../app/globals.css"), "utf8");
    const rule = css.match(/\.ascii-art\s*{([^}]*)}/)?.[1] ?? "";

    // Rows differ in length, so centring them would shear the drawing.
    expect(rule).toContain("text-align: left;");
    // Tailwind's text-* utilities set a line-height after this rule.
    expect(rule).toContain("line-height: 1.2 !important;");
    expect(rule).toContain("white-space: pre;");
  });

  it("has every palette colour in app/globals.css, for light and for dark", () => {
    const css = fs.readFileSync(path.join(__dirname, "../../app/globals.css"), "utf8");
    const [, light, dark] =
      css.match(/ASCII ART[\s\S]*?:root\s*{([^}]*)}[\s\S]*?\.dark,[^{]*{([^}]*)}/) ?? [];

    expect(light).toBeDefined();
    for (const [name, colour] of Object.entries(asciiPalette)) {
      expect(light).toContain(`--ascii-${name}: ${colour.light};`);
      expect(dark).toContain(`--ascii-${name}: ${colour.dark};`);
      expect(css).toContain(`.ascii-${name} { color: var(--ascii-${name}); }`);
    }
  });
});
