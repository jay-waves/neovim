local M = {}
local api = vim.api
local windows = vim.fn.has("win32") == 1
local ssh = vim.env.SSH_CONNECTION ~= nil or vim.env.SSH_TTY ~= nil
local fixed_drives = {}

local function is_remote(path)
    if ssh or (path:match("^%a[%w+.-]*://") and not path:match("^%a://")) then return true end
    if not windows then return false end
    path = path:gsub("\\", "/"):gsub("^//%?/UNC/", "//"):gsub("^//%?/", "")
    if vim.startswith(path, "//") then return true end
    local drive = path:match("^(%a:)/")
    if not drive or fixed_drives[drive] then return false end
    local kind = vim.fn.libcallnr("kernel32.dll", "GetDriveTypeA", drive .. "\\")
    if kind == 3 then fixed_drives[drive] = true end
    return kind == 4
end

local function local_file(buf)
    if not api.nvim_buf_is_loaded(buf) or vim.bo[buf].buftype ~= "" then return end
    local name = api.nvim_buf_get_name(buf)
    if name ~= "" and not is_remote(name) then return name end
end

local function status_mark(xy)
    if xy == "??" then return "?" end
    if xy == "AA" or xy == "DD" or xy:find("U") then return "U" end
    return xy:match("D") or xy:match("A") or (xy:match("[MT]") and "M") or xy:match("[RC]")
end

local function setup_status(group)
    local pending = {}
    local function refresh(args)
        local buf = args.buf
        local name = local_file(buf)
        local token = {}
        pending[buf] = name and token or nil
        if not name then
            vim.b[buf].file_git_status = nil
            return
        end
        vim.defer_fn(function()
            if pending[buf] ~= token then return end
            vim.system({ "git", "--no-optional-locks", "--literal-pathspecs", "-C", vim.fs.dirname(name),
                "status", "--porcelain=v1", "-z", "--", vim.fs.basename(name) }, { timeout = 5000 },
                vim.schedule_wrap(function(result)
                    if pending[buf] ~= token then return end
                    pending[buf] = nil
                    if not api.nvim_buf_is_valid(buf) or api.nvim_buf_get_name(buf) ~= name then return end
                    local mark = result.code == 0 and status_mark(result.stdout:sub(1, 2))
                    vim.b[buf].file_git_status = mark and (" [" .. mark .. "]") or nil
                    vim.cmd.redrawstatus()
                end))
        end, 80)
    end
    api.nvim_create_autocmd({ "BufReadPost", "BufWritePost", "BufFilePost", "FocusGained" },
        { group = group, callback = refresh })
    api.nvim_create_autocmd("BufWipeout", { group = group, callback = function(args) pending[args.buf] = nil end })
end

-- Git C-quotes unusual pathnames in patch headers. Numstat's NUL-separated
-- filenames are literal, including tabs and newlines.
local function patch_path(header)
    header = header:gsub("\t$", "")
    if header:sub(1, 1) == '"' then
        local escapes = { a = "\a", b = "\b", t = "\t", n = "\n", v = "\v", f = "\f", r = "\r" }
        header = header:sub(2, -2):gsub("\\([0-7]?[0-7]?.)", function(c)
            if #c == 3 then return string.char(tonumber(c, 8)) end
            return escapes[c] or c
        end)
    end
    return header:sub(3) -- Strip the explicit b/ destination prefix.
end

local function diff_items(output, root)
    local files, by_path, added, removed = {}, {}, 0, 0
    local split = output:find("\0\0", 1, true)
    if not split then return files, added, removed end
    for ins, del, path in output:sub(1, split):gmatch("([%d%-]+)\t([%d%-]+)\t([^%z]+)%z") do
        local item = { filename = vim.fs.joinpath(root, path), valid = 1, lnum = 1,
            text = ins == "-" and "Binary" or ("+%s -%s"):format(ins, del) }
        files[#files + 1], by_path[path] = item, item
        added, removed = added + (tonumber(ins) or 0), removed + (tonumber(del) or 0)
    end
    for dest, row in output:sub(split + 2):gmatch("\n%-%-%- [^\n]*\n%+%+%+ ([^\n]+)\n@@+ [^+\n]*%+(%d+)") do
        if dest ~= "/dev/null" then
            local path = patch_path(dest)
            local item = by_path[path]
            if item then
                item.lnum = math.max(1, tonumber(row))
                by_path[path] = nil
            end
        end
    end
    return files, added, removed
end

function M.setup()
    local group = api.nvim_create_augroup("PersonalGit", { clear = true })
    if vim.fn.executable("git") == 1 then setup_status(group) end
    local gs, diff_win, building_list

    local function attach(buf)
        if local_file(buf) and not vim.b[buf].gitsigns_status_dict then gs.attach({ bufnr = buf }) end
    end
    local function setup_hunks()
        if gs or is_remote(vim.fn.getcwd()) or is_remote(vim.uv.cwd()) then return end
        vim.pack.add({ "https://github.com/lewis6991/gitsigns.nvim" }, { load = false })
        gs = require("gitsigns")
        gs.setup({ auto_attach = false, signcolumn = false, numhl = false, linehl = false })
        -- The status line doesn't use gitsigns' cwd branch. Its DirChanged
        -- handler otherwise walks up the new directory, including network shares.
        api.nvim_clear_autocmds({ group = "gitsigns", event = "DirChanged" })
        api.nvim_create_autocmd({ "BufReadPost", "BufFilePost", "BufWritePost" },
            { group = group, callback = function(args) attach(args.buf) end })
        for _, buf in ipairs(api.nvim_list_bufs()) do attach(buf) end
        vim.keymap.set("n", "<leader>G", gs.preview_hunk_inline, { desc = "Preview Git hunk inline" })
    end

    for key, direction in pairs({ n = "next", N = "prev" }) do
        vim.keymap.set("n", key, function()
            if diff_win and api.nvim_win_is_valid(diff_win)
                and api.nvim_win_get_tabpage(diff_win) == api.nvim_get_current_tabpage()
                and vim.b.gitsigns_status_dict then
                return "<Cmd>Gitsigns nav_hunk " .. direction .. "<CR>"
            end
            return key
        end, { expr = true, desc = "Navigate Git hunks or search matches" })
    end
    local function highlight_changes(enabled)
        if gs then
            gs.toggle_linehl(enabled)
            gs.toggle_deleted(enabled)
        end
    end
    api.nvim_create_autocmd("WinClosed", { group = group, callback = function(args)
        if tonumber(args.match) == diff_win then
            diff_win = nil
            highlight_changes(false)
        end
    end })

    vim.keymap.set("n", "<leader>g", function()
        local list = vim.fn.getqflist({ title = 0, winid = 0 })
        if list.title == "Git changed files" and list.winid ~= 0 then return vim.cmd.cclose() end
        if building_list then return end
        if vim.fn.executable("git") ~= 1 then return vim.notify("Git is not installed", vim.log.levels.WARN) end
        building_list = true
        local cwd = vim.fn.getcwd()
        vim.system({ "git", "-C", cwd, "rev-parse", "--show-toplevel" }, { timeout = 15000 },
            vim.schedule_wrap(function(repo)
                if repo.code ~= 0 then
                    building_list = false
                    local message = vim.trim(repo.stderr or "")
                    return vim.notify(message ~= "" and message or "Git repository lookup failed", vim.log.levels.WARN)
                end
                local root = repo.stdout:gsub("\r?\n$", "")
                vim.system({ "git", "-C", root, "diff", "--numstat", "-z", "--patch", "--unified=0",
                    "--no-color", "--no-ext-diff", "--no-renames", "--no-relative", "--dst-prefix=b/", "--src-prefix=a/" },
                    { timeout = 30000 }, vim.schedule_wrap(function(result)
                        building_list = false
                        if result.code ~= 0 then
                            local message = vim.trim(result.stderr or "")
                            return vim.notify(message ~= "" and message or "Git diff failed", vim.log.levels.ERROR)
                        end
                        local files, added, removed = diff_items(result.stdout, root)
                        setup_hunks()
                        if #files == 0 then return vim.notify("No unstaged Git changes") end
                        vim.fn.setqflist({}, " ", { title = "Git changed files", items = files })
                        vim.cmd.copen()
                        diff_win = vim.fn.getqflist({ winid = 0 }).winid
                        highlight_changes(true)
                        vim.wo[diff_win].winbar = (" %d changed | +%d -%d"):format(#files, added, removed)
                    end))
            end))
    end, { desc = "Toggle Git changed files" })
end

return M
