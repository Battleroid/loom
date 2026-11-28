# Your library

Your library is a personal shelf of links, pictures, files and notes that you can place on any board you edit. It is yours alone: nobody else, site admins included, sees what is in it. This page is for the people using loom; the exact rules are in [contracts](contracts.md#library).

## Putting things in

- **From a board.** Select a card, then choose **Save to library** in its menu. It works for every kind of card: notes, pictures, video, audio, files and links. A toast confirms it and links to your library. The card menu is there on boards you edit.
- **From a link.** Programs can send a link with an API key that has `library:write`, such as the loom userscript for X and Instagram (Settings › API keys).
- **The same link twice** is kept once. Saving a link you already have answers with the item you saved before. For X, Instagram and YouTube that holds however the address is written (`twitter.com` or `x.com`, `youtu.be` or `youtube.com`, extra parameters).

Everything is **copied at once**. A link is fetched when you save it, through the same safe fetcher as link cards, and its pictures and video are stored in your library. So the item still works after the original post is edited or deleted. A file from a board is stored once on disk, however many boards and libraries hold it.

## Using it

- **The Library page** (`/library`, from the header or your user menu) lists everything newest first. You can search it, show one kind (links, images, video, audio, files or notes), or tick **Unused** to see only what you have not placed yet.
  - Each item says where it went: "Unused", or "Used on 2 boards".
  - **Place on a board…** asks which board, then opens it and puts the item in the middle of the view.
  - **Delete…** removes the item from your library. Copies you already placed on boards stay where they are.
- **On a board**, the **Library** button in the toolbar opens a panel of your items, with a search. Drag an item onto the board to place it there, or click it to place it in the middle of the view. The panel is for editors only: viewers can't add anything to a board.

Placing copies the item onto the board, and it stays in your library, so you can place it again elsewhere.
- Its picture or file then counts toward that board's storage like any upload.
- A link becomes a link card in the board's default layout ("New link cards" in the Board menu), else your own (Settings), else "Post".
- A caption you wrote on a picture or link card comes along both ways.

## Storage

Each person's library holds up to `LOOM_MAX_LIBRARY_BYTES` (2 GiB unless your admin changed it; see [configuration](configuration.md)). The bar at the top of the Library page shows how much you use.
- Notes take no space.
- When the library is full, saving a picture or a link is refused until you delete something.
- A link saved into an almost full library keeps its text but leaves out the pictures that don't fit.

Items live until you delete them. Deleting one frees its files, unless a board or someone else's library still uses the same file.
