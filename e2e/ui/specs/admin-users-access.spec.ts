import { test, expect, loginAsAdmin, waitIdle, checkTrace, adminCall, deleteUsersByPrefix } from "../lib/fixtures";

// Admin dashboard: the Access tab of a user. The save path is what matters — the form posts the
// whole policy back, so the assertions read the account through the API, and the reload proves the
// page renders what was stored (not just what the form held).
const PREFIX = "uit-access-";

test.beforeEach(async ({ baseURL }) => { await deleteUsersByPrefix(baseURL!, PREFIX); });
test.afterEach(async ({ baseURL }) => { await deleteUsersByPrefix(baseURL!, PREFIX); });

async function createUser(baseURL: string, name: string) {
  const res = await adminCall(baseURL, "POST", "/Users/New", { Name: name, Password: "Uit-Access-1" });
  expect(res.status).toBe(200);
  return res.json.Id as string;
}

/** emby-checkbox inputs are covered by their label: toggle through the label and verify the state. */
async function setBox(box: any, on: boolean) {
  if ((await box.isChecked()) === on) return;
  await box.locator("xpath=..").click();
  if (on) await expect(box).toBeChecked(); else await expect(box).not.toBeChecked();
}

test("access: library checkboxes save the account's folder policy", async ({ page, baseURL, apiTrace: trace }, info) => {
  await loginAsAdmin(page);
  const userId = await createUser(baseURL!, "uit-access-libs");
  const since = trace.mark();

  await page.goto(`/web/#/dashboard/users/${userId}/access`);
  await waitIdle(page);

  const allLibraries = page.getByRole("checkbox", { name: "Enable access to all libraries" });
  const movies = page.getByRole("checkbox", { name: "Movies", exact: true });
  const shows = page.getByRole("checkbox", { name: "Shows", exact: true });

  // A new account starts with access to every library.
  await expect(allLibraries).toBeChecked();

  // Narrow it to one library: the list appears once "all libraries" is off.
  await setBox(allLibraries, false);
  await setBox(movies, true);
  await setBox(shows, false);

  await page.getByRole("button", { name: "Save", exact: true }).click();
  await waitIdle(page);

  const policy = (await adminCall(baseURL!, "GET", `/Users/${userId}`)).json.Policy;
  expect(policy.EnableAllFolders).toBe(false);
  const libraries = (await adminCall(baseURL!, "GET", "/Library/MediaFolders?isHidden=false")).json.Items as { Id: string, Name: string }[];
  const movieLibrary = libraries.find((l) => l.Name === "Movies")!;
  expect(policy.EnabledFolders).toEqual([movieLibrary.Id]);

  // The page renders what was stored, not what the form still held.
  await page.reload();
  await waitIdle(page);
  await expect(page.getByRole("checkbox", { name: "Enable access to all libraries" })).not.toBeChecked();
  await expect(page.getByRole("checkbox", { name: "Movies", exact: true })).toBeChecked();
  await expect(page.getByRole("checkbox", { name: "Shows", exact: true })).not.toBeChecked();

  // And back to every library: the stored list is emptied.
  await setBox(page.getByRole("checkbox", { name: "Enable access to all libraries" }), true);
  await page.getByRole("button", { name: "Save", exact: true }).click();
  await waitIdle(page);
  const restored = (await adminCall(baseURL!, "GET", `/Users/${userId}`)).json.Policy;
  expect(restored.EnableAllFolders).toBe(true);
  expect(restored.EnabledFolders).toEqual([]);

  checkTrace("users-access", info.project.metadata.target, trace, since);
});
