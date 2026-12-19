import { render, screen } from "@testing-library/react";

import { AsciiBar, filledCells } from "./ascii-bar";
import { AsciiLamp } from "./ascii-lamp";
import { AsciiScene } from "./ascii-scene";
import { AsciiTrack } from "./ascii-track";
import { Brand } from "./brand";

describe("AsciiScene", () => {
  it.each([
    ["green", "ascii-lamp-green"],
    ["amber", "ascii-lamp-amber"],
    ["red", "ascii-lamp-red"],
  ] as const)("lights one %s lamp", (show, colour) => {
    const { container } = render(<AsciiScene show={show} />);
    const lit = container.querySelectorAll(".ascii-lit");

    expect(lit).toHaveLength(1);
    expect(lit[0].textContent).toBe("(@@@)");
    expect(lit[0]).toHaveClass(colour);
  });

  it("lights nothing for a dark signal or the end of the line", () => {
    for (const show of ["dark", "end"] as const) {
      const { container, unmount } = render(<AsciiScene show={show} />);
      expect(container.querySelector(".ascii-lit")).toBeNull();
      expect(container.textContent).not.toContain("@");
      unmount();
    }
  });

  it("shows the buffer stop at the end of the line", () => {
    const { container } = render(<AsciiScene show="end" />);
    expect(container.textContent).toContain("[___X___]");
  });

  it("has a train only when asked, rolling in once or shuttling while waiting", () => {
    const { container, rerender } = render(<AsciiScene show="red" />);
    expect(container.textContent).not.toContain("enclii");

    rerender(<AsciiScene show="red" train />);
    expect(container.textContent).toContain("enclii");
    expect(container.querySelector(".ascii-roll")).not.toBeNull();

    rerender(<AsciiScene show="amber" train="waiting" />);
    expect(container.querySelector(".ascii-shuttle")).not.toBeNull();
    expect(container.querySelector(".ascii-roll")).toBeNull();
  });

  it("is hidden from screen readers", () => {
    const { container } = render(<AsciiScene show="green" train />);
    expect(container.firstElementChild).toHaveAttribute("aria-hidden", "true");
  });
});

describe("AsciiTrack", () => {
  it("draws a rail, sleepers and grass wider than any window", () => {
    const { container } = render(<AsciiTrack />);
    const rows = Array.from(container.querySelectorAll("pre > span")).map((row) => row.textContent ?? "");

    expect(rows).toHaveLength(3);
    for (const row of rows) {
      expect(row.length).toBeGreaterThanOrEqual(480);
    }
    expect(rows[0]).toMatch(/^=+$/);
    expect(rows[1].startsWith("_|__|__|__|_")).toBe(true);
  });

  it("joins the rail into one run instead of hundreds", () => {
    const { container } = render(<AsciiTrack />);
    const rail = container.querySelector("pre > span");
    expect(rail?.querySelectorAll("span")).toHaveLength(1);
  });
});

describe("AsciiBar", () => {
  it("fills cells in proportion, and shows any amount above zero", () => {
    expect(filledCells(0, 20)).toBe(0);
    expect(filledCells(0.001, 20)).toBe(1);
    expect(filledCells(0.5, 20)).toBe(10);
    expect(filledCells(1, 20)).toBe(20);
    expect(filledCells(7, 20)).toBe(20);
    expect(filledCells(-1, 20)).toBe(0);
    expect(filledCells(Number.NaN, 20)).toBe(0);
  });

  it("is always the same width", () => {
    for (const fraction of [0, 0.25, 1]) {
      const { container, unmount } = render(<AsciiBar fraction={fraction} cells={12} />);
      expect(container.textContent).toHaveLength(14);
      expect(container.textContent).toMatch(/^\[#*\.*\]$/);
      unmount();
    }
  });
});

describe("AsciiLamp", () => {
  it("tells lit from dark by glyph, hidden unless it is given a label", () => {
    const { container, rerender } = render(<AsciiLamp />);
    expect(container.textContent).toBe("(@)");
    expect(container.firstElementChild).toHaveAttribute("aria-hidden", "true");

    rerender(<AsciiLamp show="dark" label="Power: off" />);
    expect(screen.getByRole("img", { name: "Power: off" }).textContent).toBe("( )");
  });
});

describe("Brand", () => {
  it("titles the page with the name, the drawing hidden", () => {
    const { container } = render(<Brand />);
    expect(screen.getByRole("heading", { name: "Enclii" })).toBeInTheDocument();
    expect(container.querySelector("pre")).toHaveAttribute("aria-hidden", "true");
    expect(container.querySelector("pre")?.textContent?.split("\n")).toHaveLength(8);
  });

  it("scales the same wordmark for a bar, without a heading unless asked", () => {
    const { container } = render(<Brand size="sm" as="div" />);
    expect(screen.queryByRole("heading")).toBeNull();
    expect(container.textContent).toContain("Enclii");
    expect(container.querySelector("pre")).toHaveClass("ascii-art-sm");
    expect(container.querySelector("pre")?.textContent?.split("\n")).toHaveLength(8);
  });
});
