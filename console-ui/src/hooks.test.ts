import { describe, expect, it } from "vitest";
import { gib, quantity } from "./hooks";

describe("quantity", () => {
  it.each([
    [undefined, 0], ["", 0], [5, 5], ["2", 2], ["250m", 0.25], ["1k", 1000], ["1K", 1000],
    ["512Mi", 512 * 1024 ** 2], ["1Gi", 1024 ** 3], ["1Ti", 1024 ** 4], ["1.5G", 1.5e9], ["2T", 2e12],
    [" 3 ", 3], ["7Xi", 7], ["abc", 0], ["-1", 0],
  ])("quantity(%j) = %d", (q, want) => expect(quantity(q as any)).toBe(want));
});

describe("gib", () => {
  it("uses one decimal below 10 GiB and none above", () => {
    expect(gib(1.5 * 1024 ** 3)).toBe("1.5 GiB");
    expect(gib(0)).toBe("0.0 GiB");
    expect(gib(16 * 1024 ** 3)).toBe("16 GiB");
  });
});
