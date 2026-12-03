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

local gs

function M.preview()
    local buf, win = api.nvim_get_current_buf(), api.nvim_get_current_win()
    if not local_file(buf) then return end
    if not gs then
        vim.pack.add({ "https://github.com/lewis6991/gitsigns.nvim" }, { load = false })
        gs = require("gitsigns")
        gs.setup({ auto_attach = false, signcolumn = false, numhl = false, linehl = false })
        -- Only attach when a local buffer needs a hunk preview.
        api.nvim_clear_autocmds({ group = "gitsigns", event = "DirChanged" })
    end
    if vim.b[buf].gitsigns_status_dict then
        gs.preview_hunk_inline()
        return
    end
    gs.attach({ bufnr = buf }, function(err)
        if err then
            vim.notify(err, vim.log.levels.WARN)
        elseif api.nvim_win_is_valid(win) and api.nvim_win_get_buf(win) == buf then
            api.nvim_win_call(win, gs.preview_hunk_inline)
        end
    end)
end

local title = "Git changed files"
local generation = 0

local function git(cwd, args, callback)
    vim.system(vim.list_extend({ "git", "-C", cwd }, args), { timeout = 30000 }, vim.schedule_wrap(callback))
end

local function changes(query)
    if vim.fn.executable("git") ~= 1 then
        vim.notify("Git is not installed", vim.log.levels.ERROR)
        return
    end
    generation = generation + 1
    local request = generation
    local function failed(result)
        if request ~= generation then return true end
        if result.code == 0 then return false end
        local message = vim.trim(result.stderr or "")
        vim.notify(message ~= "" and message or "Git command failed", vim.log.levels.ERROR)
        return true
    end

    git(vim.fn.getcwd(), { "rev-parse", "--show-toplevel" }, function(repo)
        if failed(repo) then return end
        local root = repo.stdout:gsub("[\r\n]+$", "")
        git(root, { "diff", "--numstat", "-z", "--no-renames", "--no-relative", "--" }, function(diff)
            if failed(diff) then return end
            local items = {}
            local needle = vim.fn.tolower(query)
            for record in diff.stdout:gmatch("[^%z]+") do
                local added, removed, path = record:match("^([^\t]+)\t([^\t]+)\t(.+)$")
                if path and vim.fn.tolower(path):find(needle, 1, true) then
                    items[#items + 1] = {
                        filename = vim.fs.joinpath(root, path),
                        lnum = 1,
                        text = added == "-" and "Binary" or ("+%s -%s"):format(added, removed),
                    }
                end
            end
            require("quickfix").show({ title = title, items = items },
                query == "" and "No unstaged Git changes" or "No matching Git changes")
        end)
    end)
end

local function is_open()
    local list = vim.fn.getqflist({ title = 0, winid = 0 })
    return list.title == title and list.winid ~= 0
end

function M.setup()
    api.nvim_create_user_command("GitChanges", function(args) changes(args.args) end, {
        nargs = "*", desc = "List unstaged Git changes in Quickfix",
    })
    vim.keymap.set("n", "<leader>g", function()
        if is_open() then
            generation = generation + 1
            vim.cmd.cclose()
        else
            changes("")
        end
    end, { desc = "Toggle Git changed files" })
    vim.keymap.set("n", "<leader>G", M.preview, { desc = "Preview Git hunk inline" })
    for key, direction in pairs({ n = "next", N = "prev" }) do
        vim.keymap.set("n", key, function()
            if is_open() and vim.b.gitsigns_status_dict then
                return "<Cmd>Gitsigns nav_hunk " .. direction .. "<CR>"
            end
            return key
        end, { expr = true, desc = "Navigate Git hunks or search matches" })
    end
end

return M
