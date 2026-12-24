import { render, screen } from "@testing-library/react";

import { Progress } from "./progress";
import { Spinner } from "./spinner";

describe("Progress", () => {
  it("keeps the progressbar role and values, and draws them as characters", () => {
    render(<Progress value={30} max={120} cells={8} className="h-1" />);
    const bar = screen.getByRole("progressbar");

    expect(bar).toHaveAttribute("aria-valuenow", "30");
    expect(bar).toHaveAttribute("aria-valuemax", "120");
    expect(bar.textContent).toBe("[##......]");
    // A caller's height must not squash the row of characters.
    expect(bar).toHaveClass("h-auto");
    expect(bar).not.toHaveClass("h-1");
  });

  it("copes with a zero maximum", () => {
    render(<Progress value={5} max={0} cells={4} />);
    expect(screen.getByRole("progressbar").textContent).toBe("[....]");
  });
});

describe("Spinner", () => {
  it("is four characters, hidden from screen readers", () => {
    const { container } = render(<Spinner size="sm" className="mx-auto" />);
    const spinner = container.firstElementChild;

    expect(spinner).toHaveAttribute("aria-hidden", "true");
    expect(spinner).toHaveClass("ascii-spinner", "mx-auto");
    expect(spinner?.textContent).toBe("|/-\\");
  });
});
