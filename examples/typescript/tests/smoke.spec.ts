import { test, expect } from "@playwright/test";

// Smoke test: the app loads and its one main action works.
test("loads and counts", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Sample app" })).toBeVisible();
  await page.getByRole("button", { name: "Add one" }).click();
  await expect(page.locator("#count")).toHaveText("1");
});
