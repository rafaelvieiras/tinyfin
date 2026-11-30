import { test, expect, loginAsAdmin, waitIdle, checkTrace, adminCall, deleteUsersByPrefix } from "../lib/fixtures";

// Admin dashboard: the Parental Control tab. Same method as the access tab: the form posts the whole
// policy back, so the account is read through the API and the reload proves the stored values render.
const PREFIX = "uit-parental-";

test.beforeEach(async ({ baseURL }) => { await deleteUsersByPrefix(baseURL!, PREFIX); });
test.afterEach(async ({ baseURL }) => { await deleteUsersByPrefix(baseURL!, PREFIX); });

async function createUser(baseURL: string, name: string) {
  const res = await adminCall(baseURL!, "POST", "/Users/New", { Name: name, Password: "Uit-Parental-1" });
  expect(res.status).toBe(200);
  return res.json.Id as string;
}

/** emby-checkbox inputs are covered by their label: toggle through the label and verify the state. */
async function setBox(box: any, on: boolean) {
  if ((await box.isChecked()) === on) return;
  await box.locator("xpath=..").click();
  if (on) await expect(box).toBeChecked(); else await expect(box).not.toBeChecked();
}

test("parental control: rating and unrated items are saved on the account", async ({ page, baseURL, apiTrace: trace }, info) => {
  await loginAsAdmin(page);
  const userId = await createUser(baseURL!, "uit-parental-rating");
  const since = trace.mark();

  await page.goto(`/web/#/dashboard/users/${userId}/parentalcontrol`);
  await waitIdle(page);
  // The tab fills its rating select from GET /Localization/ParentalRatings after the first paint, so
  // the interaction waits for that list instead of for the page's own loading indicator.
  await expect.poll(async () => page.locator("#selectMaxParentalRating option").count(), { timeout: 20_000 }).toBeGreaterThan(1);

  // The rating list comes from GET /Localization/ParentalRatings; TV-14 is in it on both servers.
  const rating = page.locator("#selectMaxParentalRating");
  await rating.selectOption({ label: "TV-14" });
  await setBox(page.getByRole("checkbox", { name: "Movies", exact: true }), true);

  await page.getByRole("button", { name: "Save", exact: true }).click();
  await waitIdle(page);

  // The save is a policy POST the page fires without waiting for it, so the read is polled: the
  // assertion is about what the server stored, not about how fast the page's promise settled.
  await expect.poll(async () => {
    const policy = (await adminCall(baseURL!, "GET", `/Users/${userId}`)).json.Policy;
    return [policy.MaxParentalRating, policy.BlockUnratedItems];
  }, { timeout: 15_000 }).toEqual([14, ["Movie"]]);

  // Reload: the stored rating is selected again and the unrated box is still checked.
  await page.reload();
  await waitIdle(page);
  await expect(page.locator("#selectMaxParentalRating")).toHaveValue(/.+/);
  const selected = await page.locator("#selectMaxParentalRating option:checked").textContent();
  expect(selected).toContain("TV-14");
  await expect(page.getByRole("checkbox", { name: "Movies", exact: true })).toBeChecked();
  await expect(page.getByRole("checkbox", { name: "Shows", exact: true })).not.toBeChecked();

  checkTrace("users-parental-control", info.project.metadata.target, trace, since);
});
