package dashboard

// finderCSS styles the file-manager shell (toolbar · sidebar · grid/list ·
// seal line). Layered on top of styleCSS, which supplies the sumi-e tokens and
// the simpler pages (sign-in, settings, upload result). Only the library uses
// this, so its class names don't collide with those pages.
const finderCSS = `
html{height:100%}
body{min-height:100%;overflow:auto;background:var(--panel-2);padding:1.6rem}
/* a floating Finder window on a sumi desktop */
.finder{width:min(1140px,100%);height:min(calc(100dvh - 3.2rem),840px);margin:0 auto;position:relative;
  display:flex;flex-direction:column;background:var(--bg);border:1px solid var(--line);
  border-radius:14px;overflow:hidden;box-shadow:0 18px 50px rgba(0,0,0,.22)}
@media(max-width:640px){
  html,body{overflow-x:hidden}
  body{padding:0}
  .finder{width:100%;height:100dvh;border-radius:0;border:none;box-shadow:none}
}

/* toolbar */
.toolbar{flex:0 0 auto;display:flex;align-items:center;gap:1rem;padding:.55rem 1rem;
  border-bottom:1px solid var(--line);background:var(--panel)}
.brand{display:flex;align-items:center;color:var(--accent);flex:0 0 auto;line-height:0}
.brand .mark{width:23px;height:23px;display:block;transition:transform .2s}
.brand:hover .mark{transform:rotate(30deg)}
.crumbs{flex:1;min-width:0;display:flex;flex-wrap:wrap;align-items:center;gap:.3rem;font-size:.95rem}
.crumbs a{color:var(--muted)} .crumbs a:hover{color:var(--accent);text-decoration:none}
.crumbs .here{color:var(--text);font-weight:600}
.crumbs .sep{color:var(--muted);opacity:.45}
.tools{display:flex;align-items:center;gap:.5rem}
.tb-div{width:1px;height:20px;background:var(--line);flex:0 0 auto;margin:0 .1rem}
/* segmented group: icon view · list view · sort. No overflow:hidden so the sort
   dropdown can escape; the ends are rounded via first/last child instead. */
.viewtoggle{display:inline-flex;border:1px solid var(--line);border-radius:8px;background:var(--bg)}
.viewtoggle>a,.viewtoggle .vt-sort{display:inline-flex;align-items:center;justify-content:center;height:31px;
  padding:0 .52rem;color:var(--muted);line-height:0;border-left:1px solid var(--line)}
.viewtoggle>a:first-child{border-left:none;border-radius:7px 0 0 7px}
.viewtoggle .sortmenu:last-child .vt-sort{border-radius:0 7px 7px 0}
.viewtoggle svg{width:15px;height:15px}
.viewtoggle>a:hover,.vt-sort:hover{text-decoration:none;color:var(--text);background:var(--panel-2)}
.viewtoggle>a.on{background:var(--accent-soft);color:var(--accent)}
.viewtoggle>a.on:hover{background:var(--accent-soft-hi);color:var(--accent)}
/* sort segment: shows the current direction as its icon; opens the sort menu. */
.vt-sort{cursor:pointer;list-style:none}
.vt-sort::-webkit-details-marker{display:none}
.sortmenu[open] .vt-sort{background:var(--panel-2);color:var(--text)}
/* collapsible search: a magnifier that expands to an input on focus (or when a
   query is active). Pure CSS, :focus-within + a server-set .open class, no JS. */
.tb-search{display:inline-flex}
.tb-search-btn{display:inline-flex;align-items:center;gap:.2rem;height:31px;padding:0 .5rem;cursor:text;
  border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--muted)}
.tb-search-btn svg{width:16px;height:16px;flex:0 0 auto}
.tb-search input{width:0;min-width:0;padding:0;border:none;background:none;outline:none;
  font:inherit;font-size:.85rem;color:var(--text);transition:width .18s ease}
.tb-search input::placeholder{color:var(--muted)}
.tb-search:focus-within{outline:2px solid var(--accent);outline-offset:1px;border-radius:8px}
.tb-search:focus-within .tb-search-btn,.tb-search.open .tb-search-btn{color:var(--text);border-color:var(--muted)}
.tb-search:focus-within input,.tb-search.open input{width:150px;padding-left:.15rem}
.upbtn{display:inline-flex;align-items:center;gap:.34rem;font-size:.85rem;font-weight:600;cursor:pointer;
  padding:.32rem .78rem;border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--text)}
.upbtn:hover{background:var(--panel-2);border-color:var(--muted)}
.upbtn input{display:none}
.tb-btn{display:inline-flex;align-items:center;gap:.34rem;font:inherit;font-size:.85rem;font-weight:600;cursor:pointer;
  padding:.32rem .78rem;border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--text);white-space:nowrap}
.tb-btn svg{width:15px;height:15px}
.tb-btn:hover{background:var(--panel-2);border-color:var(--muted)}
/* Upload is the toolbar's one primary action, accent-filled, labeled. */
/* Upload wears the same soft cinnabar wash as the selection states, kept a touch
   more present with a cinnabar-tinted border + bold label so it still reads as the
   primary action, no solid block anywhere now. */
.tb-btn.primary{background:var(--accent-soft);border-color:var(--accent-line);color:var(--accent)}
.tb-btn.primary:hover{background:var(--accent-soft-hi);border-color:var(--accent);color:var(--accent)}
summary.tb-btn{list-style:none}
summary.tb-btn::-webkit-details-marker{display:none}
.tb-btn input{display:none}
/* icon-only toolbar button (account gear) */
.tb-icon{display:inline-flex;align-items:center;justify-content:center;width:32px;height:31px;cursor:pointer;
  border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--muted);list-style:none}
.tb-icon::-webkit-details-marker{display:none}
.tb-icon svg{width:16px;height:16px}
.tb-icon:hover{background:var(--panel-2);border-color:var(--muted);color:var(--text)}
.acctmenu[open]>.tb-icon{background:var(--panel-2);border-color:var(--muted);color:var(--text)}
/* account chip: the signed-in user's avatar (proxied) or an identicon fallback */
.avatar-btn{display:inline-flex;align-items:center;justify-content:center;width:31px;height:31px;padding:0;cursor:pointer;
  border:1px solid var(--line);border-radius:50%;background:var(--bg);list-style:none;overflow:hidden}
.avatar-btn::-webkit-details-marker{display:none}
.avatar-btn:hover,.acctmenu[open]>.avatar-btn{border-color:var(--muted)}
.avatar{width:100%;height:100%;border-radius:50%;object-fit:cover;display:block;background:var(--panel-2)}
.acct-menu{min-width:170px}
.acct-id{padding:.4rem .6rem .15rem;display:flex;flex-direction:column;gap:.1rem;min-width:0}
.acct-name{font-weight:600;font-size:.9rem;color:var(--text);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.acct-id .acct-npub{display:block;width:100%;padding:0;border:none;background:none;cursor:pointer;text-align:left;
  font-family:var(--mono);font-size:.7rem;color:var(--muted);overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.acct-id .acct-npub:hover{background:none;color:var(--text)}
/* toolbar sort dropdown */
.sortmenu{position:relative;display:inline-flex}
.sort-menu{position:absolute;z-index:45;top:calc(100% + 7px);right:0;min-width:154px;display:flex;flex-direction:column;
  padding:.3rem;background:var(--panel);border:1px solid var(--line);border-radius:10px;box-shadow:0 14px 34px -12px rgba(0,0,0,.5)}
.sort-menu a{display:block;font:inherit;font-size:.83rem;padding:.4rem .55rem;border-radius:6px;color:var(--text);text-decoration:none}
.sort-menu a:hover{background:var(--panel-2)}
.sort-menu a.on{color:var(--accent);font-weight:600}

/* body split */
.split{flex:1;display:flex;min-height:0}
.sidebar{flex:0 0 208px;overflow-y:auto;padding:.9rem .55rem;border-right:1px solid var(--line);background:var(--panel)}
.sb-sec{display:flex;align-items:center;font-family:var(--mono);font-size:.64rem;text-transform:uppercase;letter-spacing:.09em;
  color:var(--muted);margin:1.1rem .5rem .3rem}
.sb-sec:first-child{margin-top:.1rem}
/* right-aligned item count on a zone header (Folders 7, Peers 1) */
.sb-secn{margin-left:auto;font-family:var(--mono);font-size:.7rem;letter-spacing:0;text-transform:none;color:var(--muted)}
/* Foldable sidebar group. The header is a row-weight button (caret + label +
   count) that reads like a top-level tree node, matching the item rows below it;
   the collapsed class hides the group's items. Fold state lives in the hanami_sb
   cookie so it survives the sidebar re-render on navigation (readSidebarCollapsed). */
.sb-toggle{display:flex;align-items:center;gap:.45rem;width:100%;margin:.55rem 0 .1rem;padding:.3rem .55rem;
  background:none;border:0;border-radius:7px;cursor:pointer;text-align:left;font-family:inherit;font-size:.9rem;color:var(--text)}
.sb-toggle:hover{background:var(--panel-2)}
.sb-caret{flex:0 0 auto;width:0;height:0;border-left:5px solid currentColor;border-top:4px solid transparent;
  border-bottom:4px solid transparent;opacity:.5;transition:transform .12s ease}
.sb-grp:not(.collapsed) .sb-caret{transform:rotate(90deg)}
.sb-toggle .sb-n{margin-left:auto;font-family:var(--mono);font-size:.7rem;color:var(--muted)}
/* a zone-header-weight collapse toggle: reads like the .sb-sec zone labels
   (uppercase, mono, muted) but stays clickable to fold its list. Used for Folders,
   so the folder tree is a zone yet still collapses. Defined after .sb-toggle so it
   wins the shared properties (font-size, colour, top margin). */
.sb-zhead{margin-top:1.1rem;font-family:var(--mono);font-size:.64rem;text-transform:uppercase;letter-spacing:.09em;color:var(--muted)}
.sb-grp.collapsed .sb-grp-items{display:none}
/* when the live poll empties the Peers group (last peer removed), the wrapper is
   left in place by the out-of-band inner swap; hide it so no stray margin shows */
/* the Peers group keeps a hidden poller even at zero peers (so add-first/remove-
   last update live), so hide the wrapper whenever it has no actual peer content */
#sb-peers:not(:has(.sb-toggle)){display:none}
/* indent items under their header so each group reads as a tree */
.sb-grp-items .sb-item{padding-left:1.05rem}
/* a peer is a private federated location, not a public server: a square status
   dot tells it apart from the round server dot at a glance */
.sb-peer .dot{border-radius:2px}
.sb-item{display:flex;align-items:center;gap:.5rem;padding:.3rem .55rem;border-radius:7px;font-size:.9rem;color:var(--text)}
a.sb-item:hover{background:var(--panel-2);text-decoration:none}
/* Selected = a soft cinnabar wash + cinnabar label/icon (the seal whispers);
   the solid cinnabar is reserved for the Upload button. Distinct from the grey
   hover, and readable in both themes since the tint is translucent. */
.sb-item.on{background:var(--accent-soft);color:var(--accent)}
.sb-item.on:hover{background:var(--accent-soft-hi);color:var(--accent)}
.sb-item .gi{width:1em;text-align:center;color:var(--muted);display:inline-flex;align-items:center;justify-content:center}
.sb-item .gi svg{width:13px;height:13px}
.sb-item.on .gi{color:var(--accent)}
.sb-label{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.sb-item .ct{flex:0 0 auto;font-family:var(--mono);font-size:.7rem;color:var(--muted)}
.sb-item.on .ct{color:var(--accent);opacity:.75}

.dot{width:7px;height:7px;border-radius:50%;background:var(--muted);opacity:.35;flex:0 0 auto}
.dot.up{background:var(--good);opacity:1}
.dot.warn{background:var(--warn);opacity:1}

/* main scroll area */
.main{flex:1;overflow-y:auto;padding:1.3rem 1.4rem 3rem}

/* themed scrollbars, thin floating pills, sumi ink, adapt to light/dark */
.main,.sidebar,body{scrollbar-width:thin;scrollbar-color:var(--line) transparent}
.main::-webkit-scrollbar,.sidebar::-webkit-scrollbar,body::-webkit-scrollbar{width:12px;height:12px}
.main::-webkit-scrollbar-track,.sidebar::-webkit-scrollbar-track,body::-webkit-scrollbar-track{background:transparent}
.main::-webkit-scrollbar-thumb,.sidebar::-webkit-scrollbar-thumb,body::-webkit-scrollbar-thumb{
  background:var(--line);border:3px solid transparent;background-clip:content-box;border-radius:99px}
.main:hover::-webkit-scrollbar-thumb,.sidebar:hover::-webkit-scrollbar-thumb,body:hover::-webkit-scrollbar-thumb{
  background:var(--muted)}
.main::-webkit-scrollbar-thumb:active,.sidebar::-webkit-scrollbar-thumb:active{background:var(--accent)}
.main::-webkit-scrollbar-corner{background:transparent}

/* icon grid */
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(116px,1fr));gap:1.3rem .6rem}
.card{display:flex;flex-direction:column;align-items:center;text-align:center;padding:.5rem .3rem;
  border-radius:10px;color:var(--text)}
.card:hover{background:var(--panel);text-decoration:none}
.card:focus-visible{outline:2px solid var(--accent);outline-offset:2px}
.thumb{width:92px;height:92px;display:flex;align-items:center;justify-content:center;margin-bottom:.45rem;position:relative}
.thumb img{width:100%;height:100%;object-fit:cover;border-radius:8px;border:1px solid var(--line)}
/* document glyph with a folded corner */
/* File placeholder = a paper card. Fill + edge tinted with --text (like the
   folder) so it reads on either ground instead of blending into the dark bg; a
   touch lighter than the folder so a file reads as "paper" vs "folder". */
.glyph{width:70px;height:88px;position:relative;border-radius:5px;
  background:var(--panel);border:1px solid var(--line);
  display:flex;align-items:flex-end;justify-content:center;padding-bottom:11px;
  font-family:var(--mono);font-size:.62rem;font-weight:600;letter-spacing:.02em;color:var(--muted)}
/* dog-ear: the folded corner reveals the page-back (bg) with a warm edge */
.glyph::after{content:"";position:absolute;top:-1px;right:-1px;border-width:0 16px 16px 0;border-style:solid;
  border-color:transparent var(--bg) var(--line) transparent}
.glyph.k-image{color:var(--good)} .glyph.k-video{color:var(--accent)} .glyph.k-audio{color:var(--good)}
/* document glyph: faint warm ruled lines so pdf/doc tiles read as a page, not a blank card */
.glyph.k-doc::before,.glyph.k-archive::before{content:"";position:absolute;left:13px;right:13px;top:18px;height:34px;
  background:repeating-linear-gradient(color-mix(in srgb,var(--muted) 55%,transparent) 0 2px,transparent 2px 9px);border-radius:1px;opacity:.85}
.glyph.k-archive::before{background:none;border:1.5px dashed color-mix(in srgb,var(--muted) 55%,transparent);height:28px;border-radius:3px}
/* play mark for a video still awaiting (or without) a captured poster */
.glyph.k-video::before{content:"";position:absolute;top:calc(50% - 6px);left:calc(50% - 4px);
  border-style:solid;border-width:7px 0 7px 12px;border-color:transparent transparent transparent var(--accent);opacity:.85}
/* folder glyph: body + tab */
/* macOS-style folder (icoFolderCard): back panel + tab behind a front pocket.
   Both are tinted with --text so the card reads on either ground; the front is a
   touch more tinted than the back for a hint of depth. */
.folder-svg{width:100%;height:auto;display:block;stroke-linejoin:round}
.folder-svg path{stroke-width:1.4}
.fld-back{fill:var(--panel);stroke:var(--line)}
.fld-front{fill:var(--panel-2);stroke:var(--line)}
/* play badge: marks a tile whose poster is a video frame, so it reads as playable
   at a glance and doesn't get mistaken for an image */
.vbadge{position:absolute;left:50%;top:50%;transform:translate(-50%,-50%);width:26px;height:26px;border-radius:50%;
  background:rgba(0,0,0,.42);display:flex;align-items:center;justify-content:center;pointer-events:none}
.vbadge::before{content:"";border-style:solid;border-width:5px 0 5px 8px;
  border-color:transparent transparent transparent #fff;margin-left:2px}
/* private seal */
.lock{position:absolute;right:2px;bottom:2px;width:18px;height:18px;border-radius:50%;background:var(--accent);
  color:#fff;font-size:.62rem;display:flex;align-items:center;justify-content:center;border:2px solid var(--bg)}
.cardname{font-size:.82rem;line-height:1.25;max-width:110px;overflow:hidden;display:-webkit-box;
  -webkit-line-clamp:2;-webkit-box-orient:vertical;word-break:break-word}
.cardmeta{font-family:var(--mono);font-size:.68rem;color:var(--muted);margin-top:.15rem;
  max-width:100%;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
/* an unnamed file shows its hash id as a clearly-secondary mono label, not a title */
.cardname.unnamed{font-family:var(--mono);font-size:.76rem;color:var(--muted);letter-spacing:.01em;
  -webkit-line-clamp:1;line-clamp:1}
/* copy count lives here for every card; color (+ a leading dot) encodes health,
   one durability signal, never a second corner badge */
.cardmeta .sep{opacity:.4;margin:0 .12rem}
.cardmeta .cnt{color:var(--muted);white-space:nowrap}
.cardmeta .cnt.h-atrisk{color:var(--warn)}
.cardmeta .cnt.h-critical,.cardmeta .cnt.h-missing{color:var(--accent)}
.list .nm-t.unnamed{font-family:var(--mono);font-size:.82rem;color:var(--muted)}
/* encrypted (private) indicator, a small line-art lock in the meta line */
.enc{display:inline-flex;align-items:center;color:var(--accent)}
.cardmeta .enc{vertical-align:-2px;margin-left:.3rem}
.cardmeta .enc svg{width:11px;height:11px}
.list .enc{vertical-align:-2px;margin-right:.25rem}
.list .enc svg{width:12px;height:12px}
/* file cell: card (opens the details/preview modal) + one actions menu */
.cell{position:relative;display:flex;flex-direction:column}
.cell .card{flex:1;cursor:pointer}

/* a single ⋯ menu per item, always visible, identical on desktop and touch */
.cmenu{position:relative;display:inline-flex}
.cmenu-btn{width:26px;height:26px;padding:0;border:none;border-radius:7px;background:none;color:var(--muted);
  cursor:pointer;display:inline-flex;align-items:center;justify-content:center;list-style:none;transition:background .12s,color .12s}
.cmenu-btn::-webkit-details-marker{display:none}
.cmenu-btn:hover,.cmenu[open]>.cmenu-btn{background:var(--panel-2);color:var(--text)}
.cmenu-btn:focus-visible{outline:2px solid var(--accent);outline-offset:1px}
/* grid: pin the menu to the tile's top-right corner over the thumbnail */
.grid .cmenu{position:absolute;top:5px;right:5px}
.grid .cmenu-btn{width:24px;height:24px;color:#ece6da;background:rgba(18,16,12,.5);
  -webkit-backdrop-filter:blur(3px);backdrop-filter:blur(3px)}
.grid .cmenu-btn:hover,.grid .cmenu[open]>.cmenu-btn{background:rgba(18,16,12,.82);color:#fff}

/* Action menu. It must escape .main's overflow clip (a plain absolute dropdown
   can't), so it's position:fixed. A transparent full-viewport layer catches the
   next click to dismiss (via the summary toggle) and blocks click-through, no
   dimming, so it reads as a context menu, not a modal. */
.cmenu[open]>.cmenu-btn::after{content:"";position:fixed;inset:0;z-index:60}
.ab-menu{position:fixed;z-index:61;min-width:210px;max-width:92vw;display:flex;flex-direction:column;padding:.4rem;
  background:var(--panel);border:1px solid var(--line);border-radius:12px;
  box-shadow:0 18px 48px -14px rgba(0,0,0,.55);text-align:left}
/* Fallback (no anchor positioning): centre it, unclipped but detached. */
.ab-menu{left:50%;top:50%;transform:translate(-50%,-50%)}
/* Modern: pin it to the ⋯ button so it's clearly attached to that file, still
   fixed so it can't be clipped, flipping up/left only at the viewport edge.
   anchor-scope keeps each tile's name local (120 menus don't cross-reference). */
@supports (anchor-name:--a){
  .cmenu{anchor-scope:--cm}
  .cmenu-btn{anchor-name:--cm}
  /* toolbar popovers (upload, account) anchor to their own trigger the same way,
     so they stay attached below-right of the button instead of the viewport. */
  .up-pop{anchor-scope:--cm}
  .up-pop>summary{anchor-name:--cm}
  .ab-menu{position-anchor:--cm;left:auto;top:auto;right:auto;bottom:auto;transform:none;
    inset-block-start:anchor(bottom);inset-inline-end:anchor(right);margin-top:6px;
    position-try-fallbacks:flip-inline, flip-block, flip-inline flip-block}
}
.ab-menu a,.ab-menu button,.ab-menu .menu-soon{display:block;width:100%;text-align:left;font:inherit;font-size:.88rem;
  padding:.55rem .7rem;border:none;background:none;color:var(--text);border-radius:7px;cursor:pointer;text-decoration:none}
.ab-menu a:hover,.ab-menu button:hover{background:var(--panel-2)}
.ab-menu form{margin:0}
.ab-menu .menu-soon{color:var(--muted);cursor:default;opacity:.6}
.ab-menu .menu-del{color:var(--accent)}
.ab-menu .menu-del:hover{background:var(--accent);color:#fff}
.menu-div{height:1px;background:var(--line);margin:.25rem .2rem}
.ab-lbl{font-family:var(--mono);font-size:.62rem;text-transform:uppercase;letter-spacing:.05em;color:var(--muted);padding:.15rem .35rem .3rem}

/* upload panel: pick destinations, then a file */
.up-pop{position:relative;display:inline-flex}
summary.upbtn{list-style:none}
summary.upbtn::-webkit-details-marker{display:none}
.up-menu{min-width:210px}
.up-target{display:flex;align-items:center;gap:.5rem;font-size:.85rem;padding:.35rem .45rem;border-radius:6px;cursor:pointer}
.up-target:hover{background:var(--panel-2)}
.up-target input{accent-color:var(--accent);width:15px;height:15px}
.up-private{color:var(--accent);font-weight:600}
.up-pick{justify-content:center;margin-top:.1rem;width:100%}

/* upload modal: file picker + name + visibility + destinations + folder */
.up-form .up-fname{font-size:.78rem;color:var(--muted);margin:.1rem 0 .1rem;word-break:break-all;min-height:1em}
.up-opt{color:var(--muted);font-weight:400}
.up-vis{display:flex;flex-direction:column;gap:.35rem;margin-bottom:.1rem}
.up-vis label{display:flex;align-items:center;gap:.4rem;font-size:.85rem;cursor:pointer}
.up-vis input{accent-color:var(--accent);width:15px;height:15px;flex:none}
.up-vis svg{width:14px;height:14px;color:var(--accent)}
.up-targets{display:flex;flex-direction:column;gap:.1rem;margin-bottom:.1rem}

/* list view */
.list{width:100%;border-collapse:collapse;font-size:.88rem}
.list th{text-align:left;font-family:var(--mono);font-size:.66rem;text-transform:uppercase;letter-spacing:.05em;
  color:var(--muted);padding:.45rem .6rem;border-bottom:1px solid var(--line)}
.list th.c,.list th.sz{text-align:right} .list th.act{text-align:right;width:1%}
.list td{padding:.42rem .6rem;border-bottom:1px solid var(--line);vertical-align:middle}
.list tr:hover td{background:var(--panel)}
.list .nm{display:flex;align-items:center;gap:.6rem;min-width:0}
.list .ic-open{display:flex;align-items:center;gap:.6rem;min-width:0;cursor:pointer;color:var(--text)}
.list .ic-open:hover .nm-t{color:var(--accent)}
.list .nm-t{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.list .ic{width:16px;height:20px;flex:0 0 auto;border:1px solid var(--line);border-radius:2px;background:var(--bg)}
.list .ic.fold{height:14px;background:var(--panel-2)}
.list .ic-thumb{width:24px;height:24px;flex:0 0 auto;object-fit:cover;border-radius:4px;border:1px solid var(--line)}
.list a{color:var(--text)} .list a:hover{color:var(--accent)}
.list td.c{text-align:right} .list td.sz{text-align:right;font-family:var(--mono);font-size:.78rem;color:var(--muted)}
.list td.act{width:1%;white-space:nowrap;text-align:right}
.badge{font-family:var(--mono);font-size:.68rem;color:var(--muted);border:1px solid var(--line);border-radius:20px;padding:.05rem .5rem;white-space:nowrap}
.badge.lock{color:var(--accent);border-color:var(--accent)}

/* durability health, a dot shown only when a file is below target */
.hdot{display:inline-block;width:8px;height:8px;border-radius:50%;flex:0 0 auto;vertical-align:middle}
.hdot.h-atrisk{background:var(--warn)}
.hdot.h-critical{background:var(--accent)}
.hdot.h-missing{background:var(--accent);box-shadow:0 0 0 2px color-mix(in srgb,var(--accent) 35%,transparent)}
.cell{position:relative}
/* sealline durability summary */
.dura{display:inline-flex;align-items:center;gap:.35rem}
.dura .hdot{width:7px;height:7px}
.dura.ok{color:var(--good)}
.dura a{color:var(--warn)}
.dura-grid{display:flex;flex-direction:column;gap:.4rem;margin:.6rem 0}
.dura-row{display:flex;align-items:center;gap:.55rem;font-size:.9rem}
.dura-row b{font-variant-numeric:tabular-nums}
.dura-row .hdot{width:9px;height:9px}
.dura-sub{color:var(--muted);font-size:.78rem;margin-left:.15rem}
.dura-prog{height:7px;border-radius:4px;background:var(--panel-2);overflow:hidden;margin:.7rem 0 .35rem}
.dura-bar{height:100%;background:var(--accent);border-radius:4px;transition:width .4s ease}
.dura-progtext{font-size:.76rem;color:var(--muted)}
/* durability meter: a stacked healthy/at-risk/critical proportion bar, shared by
   the seal line (compact) and the modal headline (full width) */
.dura-meter{display:inline-flex;height:6px;border-radius:3px;overflow:hidden;background:var(--panel-2);vertical-align:middle}
.dura-meter .seg{display:block;min-width:3px}
.dura-meter .seg.ok{background:var(--good)}
.dura-meter .seg.risk{background:var(--warn)}
.dura-meter .seg.crit{background:var(--accent)}
.dura-top{margin:.1rem 0 .2rem}
.dura-top .dura-meter{display:flex;width:100%;height:9px;border-radius:5px}
.dura-headline{margin:.6rem 0 .2rem;font-size:.95rem;color:var(--text)}
.dura-headline b{font-variant-numeric:tabular-nums;font-weight:600}

/* file-details modal */
#modal:empty{display:none}
.modal-backdrop{position:fixed;inset:0;z-index:100;background:rgba(15,13,10,.5);-webkit-backdrop-filter:blur(2px);backdrop-filter:blur(2px);cursor:zoom-out}
.modal-card{position:fixed;z-index:101;top:50%;left:50%;transform:translate(-50%,-50%);width:min(560px,92vw);
  max-height:88vh;overflow:auto;padding:1.5rem 1.6rem;background:var(--panel);border:1px solid var(--line);
  border-radius:14px;box-shadow:0 24px 60px -12px rgba(0,0,0,.5)}
.modal-x{position:absolute;top:.7rem;right:.9rem;font-size:1.4rem;line-height:1;color:var(--muted);cursor:pointer;text-decoration:none}
.modal-x:hover{color:var(--accent)}
.modal-title{font-family:var(--serif);font-size:1.15rem;margin:0 1.5rem .7rem 0;word-break:break-word}
/* a filename named in a dialog title: the cinnabar seal, not italic emphasis */
.modal-title em{font-style:normal;color:var(--accent)}
.modal-meta{display:flex;flex-wrap:wrap;gap:.4rem 1.1rem;font-size:.82rem;color:var(--muted);margin-bottom:.5rem}
.modal-meta b{color:var(--text);font-weight:600;margin-right:.3rem}
.modal-hash{font-size:.78rem;color:var(--muted);margin-bottom:.5rem;word-break:break-all}
.modal-hash b{color:var(--text);margin-right:.3rem}
.modal-url{display:flex;align-items:center;gap:.5rem;margin-bottom:.9rem}
.modal-url b{color:var(--text);font-size:.78rem;white-space:nowrap}
.modal-url input{flex:1;min-width:0;font-family:var(--mono);font-size:.74rem;padding:.4rem .55rem;
  border:1px solid var(--line);border-radius:7px;background:var(--bg);color:var(--text)}
/* copy / upload transfer dialog */
.xfer-list{display:flex;flex-direction:column;gap:.25rem;margin:.7rem 0 .2rem}
.xfer-row{display:flex;align-items:center;gap:.6rem;padding:.45rem .55rem;border-radius:8px;font-size:.9rem;cursor:default}
label.xfer-row{cursor:pointer}
label.xfer-row:hover{background:var(--panel-2)}
.xfer-row.there{opacity:.65;cursor:default}
.xfer-row input[type=checkbox]{accent-color:var(--accent);width:15px;height:15px;flex:0 0 auto}
.xfer-name{flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.xfer-badge{font-family:var(--mono);font-size:.68rem;color:var(--muted);white-space:nowrap}
.xfer-badge.ok{color:var(--good)}
.xfer-ic{width:18px;height:18px;flex:0 0 auto;display:flex;align-items:center;justify-content:center;border-radius:50%;font-size:.7rem;color:#fff}
.xfer-ic.ok{background:var(--good)} .xfer-ic.err{background:var(--accent)}
.modal-preview img,.modal-preview video{display:block;max-width:100%;max-height:52vh;margin:0 auto;border-radius:10px;border:1px solid var(--line)}
.modal-preview audio{width:100%}
.modal-noprev{font-size:.85rem;color:var(--muted);text-align:center;padding:1.5rem 0}
.modal-noprev a{color:var(--accent)}

/* rename / move modals (compact) */
.modal-card.modal-sm{width:min(420px,92vw)}
/* PDF reader: a roomy modal + the browser's native PDF viewer in an iframe */
.modal-card.modal-read{width:min(1000px,94vw)}
.pdf-frame{display:block;width:100%;height:72vh;border:1px solid var(--line);border-radius:10px;background:var(--panel-2)}
.text-frame{display:block;width:100%;height:72vh;border:1px solid var(--line);border-radius:10px;background:var(--bg)}
.pdf-fallback{padding:.5rem 0 0}
.modal-form{display:flex;flex-direction:column;gap:.5rem}
.modal-lbl{font-family:var(--mono);font-size:.66rem;text-transform:uppercase;letter-spacing:.05em;color:var(--muted)}
.modal-input{font:inherit;font-size:.95rem;padding:.5rem .65rem;border:1px solid var(--line);border-radius:8px;
  background:var(--bg);color:var(--text);width:100%;box-sizing:border-box}
.modal-input:focus{outline:2px solid var(--accent);outline-offset:1px;border-color:var(--accent)}
.modal-opt{color:var(--muted);font-weight:400;font-size:.85em}
.modal-note{font-size:.8rem;color:var(--muted);line-height:1.45;margin:.2rem 0 .1rem}
.modal-note b{color:var(--text);font-weight:600}
/* Error toast: helm swaps any >=400 response body into this [h-error] region, so a
   failed action (a validation error, an expired session) is never silent. Visible
   whenever it has content (works with JS off); enhance.js auto-dismisses + click-clears. */
.toast{position:fixed;left:50%;bottom:22px;transform:translateX(-50%);z-index:200;
  max-width:min(92vw,460px);padding:.72rem 1rem;border-radius:10px;white-space:pre-line;
  background:var(--panel);color:var(--text);border:1px solid var(--accent-line);
  box-shadow:0 16px 44px -12px rgba(0,0,0,.55);font-size:.9rem;line-height:1.4;cursor:pointer}
.toast:empty{display:none}
.modal-actions{display:flex;justify-content:flex-end;gap:.5rem;align-items:center;margin-top:.4rem}
/* bottom Close for the details/preview modal; desktop uses the corner ×, mobile shows this */
.view-close{display:none;justify-content:center;margin-top:.6rem}
.btn-go{font:inherit;font-weight:600;font-size:.85rem;padding:.45rem 1rem;border:1px solid var(--accent-line);
  border-radius:8px;background:var(--accent-soft);color:var(--accent);cursor:pointer;text-decoration:none}
.btn-go:hover{background:var(--accent-soft-hi);border-color:var(--accent)}
.btn-ghost{font:inherit;font-size:.85rem;padding:.45rem .9rem;border:1px solid var(--line);border-radius:8px;
  background:none;color:var(--muted);cursor:pointer;text-decoration:none}
.btn-ghost:hover{color:var(--text);border-color:var(--muted)}
/* share: visually-hidden but selectable (holds the URL so Copy can read it) */
.sr-only{position:absolute;width:1px;height:1px;padding:0;margin:-1px;overflow:hidden;clip:rect(0,0,0,0);border:0}
/* share: "who can access" mode picker (create dialog) */
.share-mode{display:flex;flex-direction:column;gap:.4rem;margin:.1rem 0 .2rem}
.share-mode-radio{position:absolute;opacity:0;width:0;height:0;pointer-events:none}
.share-mode-opt{display:flex;flex-direction:column;gap:.1rem;padding:.55rem .7rem;border:1px solid var(--line);border-radius:9px;cursor:pointer}
.share-mode-opt:hover{border-color:var(--muted)}
.share-mode-radio:checked+.share-mode-opt{border-color:var(--accent-line);background:var(--accent-soft)}
.share-mode-t{font-size:.88rem;color:var(--text)}
.share-mode-radio:checked+.share-mode-opt .share-mode-t{color:var(--accent);font-weight:600}
.share-mode-d{font-size:.75rem;color:var(--muted);line-height:1.4}
.share-npub{display:none;margin-top:.15rem}
#sm-npub:checked~.share-npub{display:block}
/* share: link-ready */
.share-ready-file{font-size:.95rem;font-weight:600;color:var(--text);word-break:break-word}
.share-ready-meta{font-family:var(--mono);font-size:.74rem;color:var(--muted);margin:.05rem 0 .35rem}
.share-link-row{display:flex;gap:.4rem;align-items:center}
.share-link-row .modal-input{flex:1;min-width:0;font-family:var(--mono);font-size:.78rem}
.sbtn-copy{font:inherit;font-size:.8rem;font-weight:600;padding:.42rem .9rem;border:1px solid var(--accent-line);border-radius:8px;
  flex:0 0 auto;background:var(--accent-soft);color:var(--accent);cursor:pointer;white-space:nowrap}
.sbtn-copy:hover{background:var(--accent-soft-hi);border-color:var(--accent)}
.sbtn-del{font:inherit;font-size:.8rem;padding:.42rem .85rem;border:1px solid var(--line);border-radius:8px;flex:0 0 auto;
  background:none;color:var(--accent);cursor:pointer}
.sbtn-del:hover{background:var(--accent);color:#fff;border-color:var(--accent)}
/* Shared-links PAGE (/shares): reuses the library list-view <table class="list">
   so header + rows share one set of auto-aligned, full-width columns
   (File · Who can access · Expires · Created · actions). */
.pane{max-width:960px;display:flex;flex-direction:column;gap:1.1rem}
.pane-title{font-family:var(--serif);font-size:1.6rem;font-weight:600;letter-spacing:-.01em;margin:.1rem 0 .1rem}
.pane-sub{color:var(--muted);font-size:.86rem;margin:-.2rem 0 .3rem;line-height:1.5}
/* when a pane-sub leads the pane (no title above it, e.g. the Shared view) drop
   the negative top margin so it isn't pulled under the pane's top edge */
.pane-sub-top{margin-top:.2rem}
.pane.pane-wide{max-width:none}
.share-tbl{margin-top:.4rem}
.share-tbl td{padding:.6rem}
.share-c-name{max-width:24rem}
.share-ic{width:20px;height:24px;flex:0 0 auto;display:flex;align-items:center;justify-content:center;color:var(--muted)}
.share-ic svg{width:18px;height:18px;fill:none;stroke:currentColor;stroke-width:1.3;stroke-linecap:round;stroke-linejoin:round}
.share-ic.k-image,.share-ic.k-audio{color:var(--good)}
.share-ic.k-video,.share-ic.k-folder{color:var(--accent)}
.share-av{width:20px;height:20px;flex:0 0 auto;border-radius:50%;object-fit:cover;background:var(--panel-2)}
.share-aud{display:inline-flex;align-items:center;gap:.4rem;max-width:100%;font-family:var(--mono);font-size:.78rem;color:var(--muted);vertical-align:middle}
.share-aud.gated{color:var(--accent)}
.share-aud-t{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.aud-i{width:13px;height:13px;flex:0 0 auto;fill:none;stroke:currentColor;stroke-width:1.4;stroke-linecap:round;stroke-linejoin:round}
.share-c-exp,.share-c-created{font-family:var(--mono);font-size:.78rem;color:var(--muted);white-space:nowrap}
.share-c-created{opacity:.8}
.share-soon{color:var(--warn)}
.share-r-acts{display:flex;align-items:center;gap:.45rem;justify-content:flex-end}
.share-empty-page{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:.55rem;min-height:60vh;padding:2rem 1rem;text-align:center}
.share-empty-page .empty-mark{opacity:.5}
/* move-to-folder picker: a folder tree with member counts + inline new folder */
.mv2-scope{font-family:var(--mono);font-size:.7rem;color:var(--muted);margin:.15rem 0 .6rem}
.mv2-list{display:flex;flex-direction:column;gap:.1rem;max-height:44vh;overflow:auto;margin:0 -.35rem;padding:0 .35rem;
  scrollbar-width:thin;scrollbar-color:var(--line) transparent}
.mv2-list::-webkit-scrollbar{width:12px;height:12px}
.mv2-list::-webkit-scrollbar-track{background:transparent}
.mv2-list::-webkit-scrollbar-thumb{background:var(--line);border:3px solid transparent;background-clip:content-box;border-radius:99px}
.mv2-list:hover::-webkit-scrollbar-thumb{background:var(--muted)}
.mv2-list::-webkit-scrollbar-thumb:active{background:var(--accent)}
.mv2-list form{margin:0}
.mv2-row,.mv2-out,.mv2-new{display:flex;align-items:center;gap:.6rem;width:100%;text-align:left;font:inherit;
  font-size:.9rem;background:none;border:0;border-radius:9px;padding:.5rem .55rem;cursor:pointer;color:var(--text)}
.mv2-row:hover,.mv2-out:hover,.mv2-new:hover{background:var(--panel-2)}
.mv2-row:hover .mv2-go{opacity:1;transform:translateX(0)}
.mv2-glyph{width:22px;height:17px;flex:0 0 auto;background:var(--warn);border-radius:2px 4px 4px 4px;position:relative}
.mv2-glyph::before{content:"";position:absolute;top:-5px;left:2px;width:10px;height:5px;background:var(--warn);border-radius:3px 4px 0 0}
.mv2-name{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.mv2-count{font-family:var(--mono);font-size:.7rem;color:var(--muted);font-variant-numeric:tabular-nums;flex:0 0 auto}
.mv2-go{color:var(--accent);flex:0 0 auto;opacity:0;transform:translateX(-4px);transition:opacity .15s,transform .15s}
.mv2-row.here,.mv2-row.here:hover{cursor:default;background:none}
.mv2-here{font-family:var(--mono);font-size:.62rem;text-transform:uppercase;letter-spacing:.06em;color:var(--good);
  border:1px solid var(--good);border-radius:99px;padding:.05rem .4rem;flex:0 0 auto}
.mv2-lead{width:22px;text-align:center;font-size:1.05rem;line-height:1;flex:0 0 auto}
.mv2-out{color:var(--muted)} .mv2-out:hover{color:var(--text)}
.mv2-tag{font-family:var(--mono);font-size:.66rem;color:var(--muted);flex:0 0 auto}
.mv2-new{color:var(--accent)}
.mv2-div{height:1px;background:var(--line);margin:.5rem .1rem}
@media (prefers-reduced-motion:reduce){.mv2-go{transition:none}}

/* signer reconnect banner */
.signer-banner{display:flex;align-items:center;gap:.6rem;margin:0 0 1.2rem;padding:.65rem .9rem;border-radius:10px;
  background:color-mix(in srgb,var(--accent) 10%,var(--panel));border:1px solid color-mix(in srgb,var(--accent) 30%,transparent);
  color:var(--text);font-size:.84rem;line-height:1.45}

/* pager */
.more{grid-column:1 / -1;text-align:center;color:var(--muted);font-size:.78rem;padding:1.1rem 0;font-family:var(--mono)}
.more-cell{text-align:center;color:var(--muted);font-size:.78rem;padding:.9rem 0;font-family:var(--mono)}
.pager{display:flex;align-items:center;justify-content:center;gap:1.2rem;margin:2rem 0 .5rem;
  font-family:var(--mono);font-size:.82rem}
.pager a{color:var(--accent)}
.pager .pg{color:var(--muted)}
.pager .off{color:var(--line)}

/* empty state, an invitation, not an error */
.empty-fold{display:flex;flex-direction:column;align-items:center;justify-content:center;text-align:center;
  color:var(--muted);padding:4rem 1rem 4.5rem;gap:.5rem}
/* the hanami blossom, a quiet cinnabar focal point that blooms open on entry */
.empty-mark{color:var(--accent);opacity:.55;line-height:0;margin-bottom:.5rem}
.empty-mark svg{width:78px;height:78px}
.empty-fold .big,.share-empty-page .big{font-family:var(--serif);font-size:1.5rem;color:var(--text);letter-spacing:-.01em}
.empty-recover{color:var(--muted);font-size:.76rem;line-height:1.5;margin-top:1.2rem;max-width:34ch}
.empty-sub{max-width:46ch;margin:0;font-size:.92rem;line-height:1.55;color:var(--muted);text-wrap:balance}
.empty-cta{margin-top:1.1rem;padding:.5rem 1.05rem;font-size:.9rem}
.empty-link{margin-top:.7rem;font-size:.9rem;color:var(--accent)}
.empty-link:hover{text-decoration:underline}
@media (prefers-reduced-motion:no-preference){
  .empty-mark .bloom{transform-box:fill-box;transform-origin:center;animation:bloom .8s cubic-bezier(.34,1.4,.5,1) forwards}
}
@keyframes bloom{from{transform:scale(.35) rotate(-20deg);opacity:0}to{transform:scale(1) rotate(0);opacity:1}}

/* seal line (status bar): counts on the left, durability + freshness on the
   right. Purely informational now, settings/sign-out moved to the header gear. */
.sealline{flex:0 0 auto;display:flex;justify-content:space-between;align-items:center;gap:1rem;padding:.42rem 1rem;
  border-top:1px solid var(--line);background:var(--panel);font-family:var(--mono);font-size:.72rem;color:var(--muted)}
.seal-count{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.sealid{display:flex;align-items:center;gap:.8rem;flex:0 0 auto}
/* durability status: a single status dot (green/amber/red) + "x of y synced",
   with the last-verified time as a muted "· 10m ago". Whole thing links to the
   check-&-repair panel. The dot carries the state so the text stays quiet. */
.dura-foot{display:inline-flex;align-items:center;gap:.4rem;color:var(--muted)}
.dura-foot:hover{text-decoration:none;color:var(--text)}
.dura-dot{width:7px;height:7px;border-radius:50%;flex:0 0 auto;background:var(--good)}
.dura-dot.risk{background:var(--warn)}
.dura-dot.crit{background:var(--accent)}
.dura-lbl{font-variant-numeric:tabular-nums}
.dura-ago{color:var(--muted);opacity:.8}
.dura-foot:hover .dura-ago{opacity:1}

/* mobile-only chrome (hamburger, ⋯ overflow menu, nav scrim, upload FAB): hidden
   on desktop, switched on in the @640 block below. */
.hamburger,.tb-more,.nav-scrim,.fab{display:none}

@media(max-width:640px){
  .dura-ago{display:none}
  /* Wallpaper is desktop-only (the finder is full-screen here, no backdrop shows),
     so hide the "Set/Clear wallpaper" menu action and the Settings Desktop card. */
  .menu-wallpaper,.scard-desktop{display:none}
  /* header reflow: ☰ · logo · crumbs · search · ⋯ · avatar — the logo is the
     home button (no separate Home crumb); the desktop controls (view toggle,
     sort, new folder, Upload) move into the ⋯ menu + FAB. */
  .toolbar{gap:.5rem}
  .crumbs{font-size:1rem}
  .viewtoggle,.tb-btn.primary,.tb-icon:not(.more-btn),.toolbar .tb-div{display:none}
  .hamburger{display:inline-flex;align-items:center;justify-content:center;width:34px;height:31px;flex:0 0 auto;
    border:1px solid var(--line);border-radius:8px;background:var(--bg);color:var(--muted);cursor:pointer}
  .hamburger svg{width:17px;height:17px}
  .tb-more{display:inline-flex}
  .tb-search input{width:0} .tb-search:focus-within input,.tb-search.open input{width:120px}
  /* sidebar becomes a slide-in nav drawer, toggled by the hidden #nav-open checkbox */
  .sidebar{position:fixed;z-index:60;inset-block:0;inset-inline-start:0;width:80%;max-width:290px;
    transform:translateX(-100%);transition:transform .22s ease;box-shadow:0 0 40px rgba(0,0,0,.45)}
  .nav-scrim{display:block;position:fixed;inset:0;z-index:59;background:rgba(0,0,0,.45);
    opacity:0;pointer-events:none;transition:opacity .22s ease}
  .finder:has(#nav-open:checked) .sidebar{transform:none}
  .finder:has(#nav-open:checked) .nav-scrim{opacity:1;pointer-events:auto}
  /* floating upload action button, above the seal line */
  .fab{display:inline-flex;align-items:center;justify-content:center;position:fixed;z-index:55;
    inset-inline-end:16px;inset-block-end:calc(env(safe-area-inset-bottom,0px) + 62px);
    width:52px;height:52px;border-radius:50%;border:none;background:var(--accent);color:#fff;
    box-shadow:0 8px 22px -6px rgba(0,0,0,.5);cursor:pointer}
  .fab svg{width:22px;height:22px}
  /* declutter the seal line: drop the size + "on this server", keep count + sync */
  .seal-size{display:none}
  /* every modal (upload, file preview, move, share, durability…) is a bottom sheet */
  .modal-card{position:fixed;inset:auto 0 0 0;width:100%;max-width:none;margin:0;
    max-height:90dvh;overflow-y:auto;border-radius:16px 16px 0 0;transform:none;
    animation:sheet-up .24s ease}
  .modal-card::before{content:"";display:block;width:36px;height:4px;border-radius:2px;
    background:var(--line);margin:.55rem auto .1rem;flex:0 0 auto}
  /* ---- 0.9.5 mobile pass ---- */
  /* P4: keep the last action clear of the home-indicator gesture area */
  .modal-card{padding-bottom:calc(1.2rem + env(safe-area-inset-bottom,0px))}
  .modal-card.no-anim{animation:none}          /* P2: no re-slide on an in-place poll */
  /* P6: stack modal actions full-width so the primary is within thumb reach */
  .modal-actions{flex-direction:column;align-items:stretch}
  .modal-actions .btn-go,.modal-actions .btn-ghost,.modal-actions .sbtn-copy,.modal-actions .sbtn-del{width:100%;justify-content:center}
  /* P3: the details/preview modal has no action row — give it a bottom Close on mobile */
  .view-close{display:flex}
  /* T1: lift interactive controls toward the ~44px touch guideline */
  .modal-x{min-width:44px;min-height:44px;display:inline-flex;align-items:center;justify-content:center;top:.3rem;right:.4rem}
  .btn-go,.btn-ghost,.sbtn-copy,.sbtn-del,.batch-btn{min-height:44px}
  .ab-menu a,.ab-menu button,.sort-menu a,.acct-menu a,.acct-menu button{min-height:44px;display:flex;align-items:center}
  .sb-item,.sb-toggle{min-height:40px}
  .hamburger,.tb-icon,.avatar-btn,.tb-search-btn{min-height:40px}
  .cmenu-btn{min-width:34px;min-height:34px}
  .ra-btn{width:38px;height:38px}
  .row-acts{gap:.35rem}                        /* space the reorder trio + destructive × */
  .cz-chip{width:38px;height:38px}
  .cz-emoji span{width:44px;height:44px}
  /* P1: keep breadcrumbs to one line, ellipsize long folder names */
  .crumbs{flex-wrap:nowrap;overflow:hidden}
  .crumbs a,.crumbs .here{max-width:15ch;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
  /* B2: drop low-value list columns so the Actions column can't clip off-screen */
  .list th:nth-child(3),.list td:nth-child(3),.list .c,.list .sz{display:none}
  /* B6: let the servers/relays row wrap instead of crushing the URL to nothing */
  .elist li{flex-wrap:wrap}
  .elabel{flex:1 1 100%}
  /* P5: stack a settings row that pairs a label with a wide segmented control */
  .srow:has(.seg){flex-direction:column;align-items:stretch;gap:.5rem}
  .srow:has(.seg) .seg{width:100%}
  /* T3: let long unbreakable strings (fips/urls/service_url) wrap instead of clipping */
  .scard-foot code,.srow-label,.srow-val{overflow-wrap:anywhere}
}
/* B1: touch has no hover — reveal the grid selection checkbox so multi-select is reachable */
@media(hover:none){.selbox{opacity:1;pointer-events:auto}}
@keyframes sheet-up{from{transform:translateY(100%)}to{transform:translateY(0)}}
/* the root crumb renders as a home icon */

/* Loading feedback. helm.js sets [data-h-busy] on <html> for the duration of any
   user-initiated request (click/submit) and clears it when done, it excludes
   background triggers (every-poll, intersect scroll), so this fires only for real
   actions: copy, delete, move, rename, upload, folder ops, and page navigation. */

/* Layer 1, a thin terracotta ink-sweep across the top edge of the window. */
.finder::before{content:"";position:absolute;inset-block-start:0;inset-inline:0;height:2px;z-index:80;
  pointer-events:none;opacity:0;transition:opacity .25s ease;
  background:linear-gradient(90deg,transparent,var(--accent) 40%,var(--accent) 60%,transparent);
  background-size:36% 100%;background-repeat:no-repeat;background-position:-40% 0}
html[data-h-busy] .finder::before{opacity:1;animation:h-sweep 1.05s ease-in-out infinite}
@keyframes h-sweep{from{background-position:-40% 0}to{background-position:140% 0}}

/* Layer 2, modal primary buttons carry an inline spinner while a request runs
   (the modal covers the top bar, so the action button itself shows progress). */
html[data-h-busy] .btn-go,html[data-h-busy] .btn-go2{color:transparent!important;pointer-events:none;position:relative}
html[data-h-busy] .btn-go::after,html[data-h-busy] .btn-go2::after{content:"";position:absolute;inset:0;margin:auto;
  width:14px;height:14px;border-radius:50%;border:2px solid rgba(255,255,255,.4);border-top-color:#fff;
  animation:h-spin .6s linear infinite}
@keyframes h-spin{to{transform:rotate(360deg)}}

@media (prefers-reduced-motion:reduce){
  html[data-h-busy] .finder::before{animation:none;background:var(--accent);opacity:.85}
  html[data-h-busy] .btn-go::after,html[data-h-busy] .btn-go2::after{animation:none;border-color:rgba(255,255,255,.75);border-top-color:#fff}
}

/* ---- bulk selection (zero-JS: checkboxes gathered via h-include) ---- */
/* grid: a round checkbox in the tile corner, revealed on hover or when checked.
   Invisible + click-through at rest so it never hijacks a corner click. */
.selbox{position:absolute;top:6px;left:6px;z-index:6;width:20px;height:20px;margin:0;cursor:pointer;
  appearance:none;-webkit-appearance:none;border-radius:50%;border:2px solid #fff;
  background:rgba(18,16,12,.55);-webkit-backdrop-filter:blur(3px);backdrop-filter:blur(3px);
  opacity:0;pointer-events:none;transition:opacity .12s}
.cell:hover .selbox{opacity:1;pointer-events:auto}
.selbox:checked{opacity:1;pointer-events:auto;background:var(--accent);border-color:#fff}
.selbox:checked::after{content:"";position:absolute;left:5px;top:2px;width:5px;height:9px;
  border:solid #fff;border-width:0 2px 2px 0;transform:rotate(45deg)}
.cell:has(.selbox:checked) .card{outline:2px solid var(--accent);outline-offset:2px;border-radius:8px}
/* list: an always-visible checkbox in a leading column */
.selcol{width:34px;text-align:center}
.list .selbox{position:static;opacity:1;pointer-events:auto;width:15px;height:15px;border-width:1px;
  border-color:var(--muted);background:var(--bg);backdrop-filter:none;vertical-align:middle}
.list .selbox:checked{background:var(--accent);border-color:var(--accent)}
.list .selbox:checked::after{left:4px;top:1px}
.list tr:has(.selbox:checked){background:color-mix(in srgb,var(--accent) 12%,transparent)}

/* ---- batch action bar: floats up when ≥1 file is selected ---- */
.batchbar{position:absolute;left:50%;bottom:54px;transform:translate(-50%,18px);z-index:70;
  display:flex;align-items:center;gap:.5rem;max-width:92%;flex-wrap:wrap;justify-content:center;
  padding:.5rem .7rem;border-radius:12px;background:var(--panel);border:1px solid var(--line);
  box-shadow:0 16px 44px -12px rgba(0,0,0,.55);opacity:0;pointer-events:none;
  transition:opacity .16s ease,transform .16s ease}
.finder:has(.selbox:checked) .batchbar{opacity:1;pointer-events:auto;transform:translate(-50%,0)}
.batch-lbl{font-family:var(--mono);font-size:.64rem;text-transform:uppercase;letter-spacing:.07em;color:var(--muted);padding-right:.15rem}
.batch-btn{font:inherit;font-size:.82rem;font-weight:600;padding:.34rem .72rem;border:1px solid var(--line);
  border-radius:8px;background:var(--bg);color:var(--text);cursor:pointer;text-decoration:none;white-space:nowrap}
.batch-btn:hover{background:var(--panel-2);border-color:var(--muted);text-decoration:none}
.batch-del{color:var(--accent)}
.batch-del:hover{background:var(--accent);color:#fff;border-color:var(--accent)}
.batch-clear{color:var(--muted)}

/* Folder styling: a muted tag color tints the folder icon; the emoji is a corner
   badge that overhangs the bottom-right. No separate dot. */
.fc-red{--fc:color-mix(in srgb,#ff5f57 55%,var(--muted))}
.fc-orange{--fc:color-mix(in srgb,#ff9f2f 55%,var(--muted))}
.fc-yellow{--fc:color-mix(in srgb,#ffcf3f 55%,var(--muted))}
.fc-green{--fc:color-mix(in srgb,#34c759 55%,var(--muted))}
.fc-blue{--fc:color-mix(in srgb,#0a84ff 55%,var(--muted))}
.fc-purple{--fc:color-mix(in srgb,#bf5af2 55%,var(--muted))}
.fc-gray{--fc:color-mix(in srgb,#98989f 55%,var(--muted))}
/* grid: tint the two-tone folder card (falls back to neutral when uncoloured) */
.thumb.fico .fld-front{fill:var(--fc,var(--panel-2));stroke:color-mix(in srgb,var(--fc,var(--line)) 45%,var(--line))}
.thumb.fico .fld-back{fill:color-mix(in srgb,var(--fc,var(--panel)) 60%,var(--panel));stroke:color-mix(in srgb,var(--fc,var(--line)) 45%,var(--line))}
.fbadge{position:absolute;right:-4px;bottom:-2px;font-size:28px;line-height:1;filter:drop-shadow(0 1px 2px rgba(0,0,0,.5));pointer-events:none}
/* sidebar: tint the outline glyph (stroke + light fill) + mini badge */
.sb-item .gi.fico{position:relative;color:var(--fc,var(--muted))}
.sb-item.on .gi.fico{color:var(--fc,var(--accent))}
.sb-item .gi.fico svg path{fill:color-mix(in srgb,var(--fc,transparent) 22%,transparent)}
.fbadge-s{position:absolute;right:-5px;bottom:-4px;font-size:9px;line-height:1;filter:drop-shadow(0 1px 1px rgba(0,0,0,.5))}
/* list: tint the folder box + mini badge */
.list .ic.fold{position:relative}
.list .ic.fold.fico{background:color-mix(in srgb,var(--fc) 45%,var(--panel-2));border-color:color-mix(in srgb,var(--fc) 55%,var(--line))}
.fbadge-l{position:absolute;right:-5px;bottom:-5px;font-size:11px;line-height:1;filter:drop-shadow(0 1px 1px rgba(0,0,0,.5))}
/* Customize-folder modal (swatch chips stay vivid, for clear picking) */
.cz-swatch.tag-red .cz-chip{background:#ff5f57}
.cz-swatch.tag-orange .cz-chip{background:#ff9f2f}
.cz-swatch.tag-yellow .cz-chip{background:#ffcf3f}
.cz-swatch.tag-green .cz-chip{background:#34c759}
.cz-swatch.tag-blue .cz-chip{background:#0a84ff}
.cz-swatch.tag-purple .cz-chip{background:#bf5af2}
.cz-swatch.tag-gray .cz-chip{background:#98989f}
.cz-label{font-size:.7rem;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);margin:.75rem 0 .35rem}
.cz-swatches,.cz-emojis{display:flex;flex-wrap:wrap;gap:.45rem}
.cz-emojis{margin-bottom:.55rem}
.cz-swatch,.cz-emoji{cursor:pointer;position:relative;margin:0}
.cz-swatch input,.cz-emoji input{position:absolute;opacity:0;width:0;height:0}
.cz-swatch .cz-chip{display:block;width:26px;height:26px;border-radius:50%;border:2px solid transparent;box-shadow:inset 0 0 0 1px rgba(128,128,128,.35)}
.cz-swatch.cz-none .cz-chip{background:var(--panel-2)}
.cz-swatch input:checked + .cz-chip{border-color:var(--text)}
.cz-emoji span{display:flex;align-items:center;justify-content:center;width:36px;height:36px;font-size:20px;border:1px solid var(--line);border-radius:8px;background:var(--bg)}
.cz-emoji.cz-none span{color:var(--muted);font-size:14px}
.cz-emoji input:checked + span{border-color:var(--accent);background:var(--accent-soft)}

/* Audio player bar. Lives in styleCSS (the shared base) rather than finderCSS because
   the bar renders on EVERY page that uses helmFoot: playback continues across
   navigation, so it has to draw itself wherever you land. It is [hidden] until
   player.js loads a track, so pages simply never show it otherwise.

   It deliberately mirrors .finder (same max width, radius, border and shadow) so it
   reads as a companion to the window rather than a browser chrome strip pasted
   across the viewport. Keep the two in step if .finder's geometry changes. */
.player{position:fixed;left:50%;transform:translateX(-50%);bottom:1.6rem;z-index:60;
  width:min(1140px,calc(100% - 3.2rem));box-sizing:border-box;
  display:flex;align-items:center;gap:.9rem;padding:.5rem .75rem;
  background:var(--panel);border:1px solid var(--line);border-radius:14px;
  box-shadow:0 18px 50px rgba(0,0,0,.22)}
.player[hidden]{display:none}
/* The window is sized to the viewport, so when the bar appears it has to give back
   the space it now occupies, or it covers the finder's own footer. :has() keeps this
   in CSS instead of making player.js measure and set heights. */
body:has(#player:not([hidden])) .finder{height:min(calc(100dvh - 3.2rem - 4.2rem),840px)}
.pl-toggle{flex:0 0 auto;width:34px;height:34px;border-radius:50%;border:1px solid var(--line);
  background:var(--bg);cursor:pointer;position:relative}
.pl-toggle:hover{border-color:var(--accent)}
.pl-prev,.pl-next{flex:0 0 auto;border:0;background:none;cursor:pointer;font-size:1.5rem;line-height:1;
  color:var(--muted);padding:0 .15rem}
.pl-prev:hover,.pl-next:hover{color:var(--text)}
.pl-prev[hidden],.pl-next[hidden]{display:none}
/* Triangle (paused) / two bars (playing), drawn in CSS so the shared foot needs no
   icon assets and no inline SVG. */
.pl-toggle::before{content:"";position:absolute;inset:0;margin:auto;width:0;height:0;
  border-left:10px solid var(--text);border-top:6px solid transparent;border-bottom:6px solid transparent;
  transform:translateX(1px)}
.pl-toggle.playing::before{width:9px;height:11px;border:0;transform:none;
  background:linear-gradient(to right,var(--text) 0 3px,transparent 3px 6px,var(--text) 6px 9px)}
.pl-meta{flex:0 1 15rem;min-width:0;display:flex;flex-direction:column;line-height:1.3}
.pl-name{font-size:.88rem;color:var(--text);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.pl-time{font-size:.74rem;color:var(--muted);font-variant-numeric:tabular-nums}
.pl-seek{flex:1 1 auto;min-width:80px;accent-color:var(--accent);height:4px;cursor:pointer}
.pl-close{flex:0 0 auto;border:0;background:none;cursor:pointer;font-size:1.15rem;line-height:1;
  color:var(--muted);padding:.2rem .35rem}
.pl-close:hover{color:var(--text)}
/* Phone: the finder goes full-bleed and square-cornered, so the bar follows it. */
@media(max-width:640px){
  .player{left:0;right:0;bottom:0;transform:none;width:100%;
    border-radius:0;border-left:0;border-right:0;border-bottom:0;gap:.6rem;padding:.45rem .6rem}
  body:has(#player:not([hidden])) .finder{height:calc(100dvh - 3.6rem)}
  .pl-meta{flex:1 1 auto}
  .pl-time{display:none}
  .pl-toggle{width:40px;height:40px}
  .pl-close{min-width:40px}
}
`
