const MENU_ID = "milepost-add-selection";

chrome.runtime.onInstalled.addListener(() => {
  // Menu items outlive an update, so an item an older version created under
  // another id would stay next to this one.
  chrome.contextMenus.removeAll(() => {
    chrome.contextMenus.create({
      id: MENU_ID,
      title: "Add to milepost",
      contexts: ["selection"],
    });
  });
});

chrome.contextMenus.onClicked.addListener(async (info, tab) => {
  if (info.menuItemId !== MENU_ID) return;
  // Handed over through session storage because the compose window is a
  // separate page and a URL would cap the length of a long selection.
  await chrome.storage.session.set({
    pending: {
      selection: info.selectionText ?? "",
      pageTitle: tab?.title ?? "",
      pageUrl: info.pageUrl ?? tab?.url ?? "",
    },
  });
  await chrome.windows.create({
    url: chrome.runtime.getURL("compose.html"),
    type: "popup",
    width: 520,
    height: 560,
  });
});
