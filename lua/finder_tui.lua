local M = {}
local api = vim.api
local quickfix = require("quickfix")
local active
local serial = 0
local clipboard = { paths = {} }

local function config()
    return {
        relative = "editor", row = 0, col = 0,
        width = vim.o.columns, height = vim.o.lines,
        border = "none", zindex = 60,
    }
end

local function path_key(path)
    path = vim.fs.normalize(path, { expand_env = false })
    return vim.fn.has("win32") == 1 and vim.fn.tolower(path) or path
end

local function cleanup_deleted(buf, name)
    if not api.nvim_buf_is_valid(buf) or api.nvim_buf_get_name(buf) ~= name
        or vim.bo[buf].buftype ~= "" then return end
    -- Undo may have restored the file while Finder was still open.
    local _, _, err = vim.uv.fs_lstat(name)
    if err ~= "ENOENT" then return end
    if vim.bo[buf].modified then
        vim.notify("Deleted on disk, keeping unsaved buffer: " .. name, vim.log.levels.WARN)
        return
    end
    -- Deleting a displayed buffer directly can close its splits.
    local replacement
    for _, win in ipairs(vim.fn.win_findbuf(buf)) do
        if api.nvim_win_is_valid(win) and api.nvim_win_get_buf(win) == buf then
            replacement = replacement or api.nvim_create_buf(true, false)
            api.nvim_win_set_buf(win, replacement)
        end
    end
    if api.nvim_buf_is_valid(buf) and api.nvim_buf_get_name(buf) == name then
        api.nvim_buf_delete(buf, { force = false })
    end
end

local function finish(session, code)
    if active ~= session then return end
    active = nil
    for buf, name in pairs(session.deleted or {}) do
        local ok, err = pcall(cleanup_deleted, buf, name)
        if not ok then vim.notify(tostring(err), vim.log.levels.WARN) end
    end
    local failure
    if code and code ~= 0 and api.nvim_buf_is_valid(session.buf) then
        local lines = api.nvim_buf_get_lines(session.buf, 0, -1, false)
        failure = vim.trim(table.concat(lines, "\n"))
    end
    if api.nvim_win_is_valid(session.win) then
        if api.nvim_get_current_win() == session.win then vim.cmd.stopinsert() end
        api.nvim_win_close(session.win, true)
    end
    if not code and session.job and session.job > 0 then pcall(vim.fn.jobstop, session.job) end
    if code and code ~= 0 then
        vim.notify(failure and failure ~= "" and failure or ("Finder exited with status " .. code), vim.log.levels.ERROR)
        return
    end
    local action = session.action
    if code ~= 0 or not action or not api.nvim_win_is_valid(session.origin) then return end
    api.nvim_set_current_win(session.origin)
    local ok, err = pcall(function()
        if action.path then
            vim.cmd.edit({ args = { action.path }, magic = { file = false } })
            if action.line then
                local line = math.min(api.nvim_buf_line_count(0), action.line)
                api.nvim_win_set_cursor(session.origin, { line, action.column - 1 })
            end
        elseif action.quickfix then
            quickfix.show({ title = action.title, items = action.quickfix })
        elseif action.system then
            local _, open_error = vim.ui.open(action.system)
            if open_error then error(open_error) end
        end
    end)
    if not ok then vim.notify(tostring(err), vim.log.levels.ERROR) end
end

local function start(session, exe)
    if not api.nvim_win_is_valid(session.origin) or api.nvim_get_current_win() ~= session.origin then return end
    if active then finish(active) end
    serial = serial + 1
    session.id = tostring(serial)
    session.buf = api.nvim_create_buf(false, true)
    vim.bo[session.buf].bufhidden = "wipe"
    for index, name in pairs({ [4] = "Directory", [8] = "Comment", [11] = "WarningMsg" }) do
        local color = api.nvim_get_hl(0, { name = name, link = false }).fg
        if color then vim.b[session.buf]["terminal_color_" .. index] = string.format("#%06x", color) end
    end
    local layout = config()
    layout.style = "minimal"
    session.win = api.nvim_open_win(session.buf, true, layout)
    vim.wo[session.win].winhighlight = "Normal:Normal,NormalNC:Normal,Search:,CurSearch:,IncSearch:"
    vim.wo[session.win].winblend = 0
    active = session
    local ok, job = pcall(vim.fn.jobstart, { exe, session.mode, session.id }, {
        cwd = session.cwd,
        term = true,
        on_exit = function(_, code) vim.schedule(function() finish(session, code) end) end,
    })
    if not ok or job < 1 then
        finish(session)
        vim.notify("Cannot start finder: " .. tostring(job), vim.log.levels.ERROR)
        return
    end
    session.job = job
    for _, key in ipairs({ "q", "<Esc>" }) do
        vim.keymap.set("n", key, function()
            if session.mode == "browse" then
                vim.cmd.startinsert()
                api.nvim_chan_send(session.job, "q")
            else
                finish(session)
            end
        end, { buffer = session.buf })
    end
    vim.keymap.set({ "n", "x" }, "<LeftMouse>", function()
        vim.cmd.startinsert()
    end, { buffer = session.buf })
    vim.cmd.startinsert()
end

function M.open(dir, reveal)
    local cwd = vim.fn.getcwd()
    local session = {
        mode = "browse", cwd = cwd, dir = dir or cwd, reveal = reveal or "",
        origin = api.nvim_get_current_win(),
    }
    local filename = vim.fn.has("win32") == 1 and "finder.exe" or "finder"
    local exe = vim.fs.joinpath(vim.fn.stdpath("config"), "finder", filename)
    if vim.fn.executable(exe) ~= 1 then
        vim.notify("Finder executable is missing: " .. exe, vim.log.levels.ERROR)
        return
    end
    start(session, exe)
end

local function setup_directory_browser()
    local function browse(dir)
        local name = api.nvim_buf_get_name(0)
        local current = name ~= "" and vim.bo.buftype == "" and name or nil
        M.open(dir or (current and vim.fs.dirname(current)) or vim.fn.getcwd(), not dir and current or nil)
    end
    api.nvim_create_user_command("Explore", function(args)
        browse(args.args ~= "" and vim.fn.fnamemodify(args.args, ":p") or nil)
    end, { nargs = "?", complete = "dir" })
    vim.keymap.set("n", "<leader>e", function() browse() end, { desc = "Browse directory" })
    vim.keymap.set("n", "<leader>E", function() vim.ui.open(vim.fn.getcwd()) end, { desc = "Open file manager" })

    local group = api.nvim_create_augroup("PersonalDirectoryBrowser", { clear = true })
    api.nvim_create_autocmd({ "BufReadPost", "BufWritePost" }, {
        group = group,
        callback = function(event)
            if vim.bo[event.buf].buftype == "" then
                vim.b[event.buf].finder_file_path = api.nvim_buf_get_name(event.buf)
            end
        end,
    })
    api.nvim_create_autocmd("BufEnter", {
        group = group,
        callback = function(event)
            local dir = api.nvim_buf_get_name(event.buf)
            if dir == "" or vim.bo[event.buf].buftype ~= "" or vim.b[event.buf].finder_file_path == dir
                or vim.fn.isdirectory(dir) ~= 1 then return end
            local win = api.nvim_get_current_win()
            vim.schedule(function()
                if not api.nvim_win_is_valid(win) or api.nvim_get_current_win() ~= win
                    or api.nvim_win_get_buf(win) ~= event.buf or vim.fn.isdirectory(dir) ~= 1 then return end
                local alternate = vim.fn.bufnr("#")
                vim.bo[event.buf].bufhidden = "wipe"
                if alternate > 0 and alternate ~= event.buf and api.nvim_buf_is_valid(alternate)
                    and vim.fn.isdirectory(api.nvim_buf_get_name(alternate)) ~= 1 then
                    api.nvim_win_set_buf(win, alternate)
                else
                    api.nvim_win_set_buf(win, api.nvim_create_buf(true, false))
                end
                browse(dir)
            end)
        end,
    })
end

local function resume_input(session)
    vim.schedule(function()
        if active == session and session.job and api.nvim_get_current_win() == session.win
            and api.nvim_get_current_buf() == session.buf and api.nvim_get_mode().mode ~= "t" then
            vim.cmd.startinsert()
        end
    end)
end

function M.setup()
    local group = api.nvim_create_augroup("PersonalFinderTerminal", { clear = true })
    api.nvim_create_autocmd({ "WinEnter", "FocusGained" }, { group = group, callback = function()
        if active and api.nvim_get_current_win() == active.win then resume_input(active) end
    end })
    api.nvim_create_autocmd("VimResized", { group = group, callback = function()
        if active and api.nvim_win_is_valid(active.win) then api.nvim_win_set_config(active.win, config()) end
    end })
    api.nvim_create_autocmd("WinClosed", { group = group, callback = function(event)
        local session = active
        if session and tonumber(event.match) == session.win then
            vim.schedule(function() finish(session) end)
        end
    end })
    setup_directory_browser()
end

local handlers = {}

function handlers.attach(session)
    return {
        cwd = session.cwd,
        dir = session.dir,
        reveal = session.reveal,
        cache = vim.fs.joinpath(vim.fn.stdpath("cache"), "finder"),
    }
end

function handlers.accept(session, action)
    session.action = action
    return true
end

function handlers.clipboard_get()
    return clipboard
end

function handlers.clipboard_set(_, paths)
    clipboard = { paths = paths }
    return true
end

function handlers.delete_done(session, paths)
    -- Confirming deletion returns to browsing, cancelling the pending open.
    session.action = nil
    session.deleted = session.deleted or {}
    local roots = {}
    for _, path in ipairs(paths) do roots[path_key(path)] = true end
    for _, buf in ipairs(api.nvim_list_bufs()) do
        local name = api.nvim_buf_get_name(buf)
        if name ~= "" and vim.bo[buf].buftype == "" then
            local path = path_key(name)
            if roots[path] or vim.iter(vim.fs.parents(path)):any(function(dir) return roots[dir] end) then
                session.deleted[buf] = name
            end
        end
    end
    return true
end

local function rename_targets(old, new)
    local key = path_key
    old, new = vim.fs.normalize(old), vim.fs.normalize(new)
    local prefix = key(old) .. "/"
    local targets, occupied = {}, {}
    for _, buf in ipairs(api.nvim_list_bufs()) do
        local name = api.nvim_buf_get_name(buf)
        if name ~= "" and vim.bo[buf].buftype == "" then
            name = vim.fs.normalize(name)
            occupied[key(name)] = buf
            if key(name) == key(old) or vim.startswith(key(name), prefix) then
                targets[buf] = new .. name:sub(#old + 1)
            end
        end
    end
    for buf, target in pairs(targets) do
        local conflict = occupied[key(target)]
        assert(not conflict or conflict == buf, "A buffer already uses " .. target)
    end
    return targets
end

function handlers.rename_prepare(_, old, new)
    rename_targets(old, new)
    return true
end

function handlers.rename_done(_, old, new)
    for buf, target in pairs(rename_targets(old, new)) do
        api.nvim_buf_set_name(buf, target)
    end
    return true
end

function M.rpc(id, method, ...)
    local session = active
    assert(session and session.id == id and api.nvim_win_is_valid(session.win), "Finder session ended")
    return assert(handlers[method], "Unknown finder operation")(session, ...)
end

return M
