local M = {}
local api = vim.api

-- Floating windows --------------------------------------------------------
function M.float_config(height)
    local width = math.max(1, math.min(vim.o.columns - 2, 80, math.max(40, math.floor(vim.o.columns * 0.6))))
    -- Keep the prompt at the same height as ':'; results grow downwards.
    local row = math.max(0, math.floor((vim.o.lines - 3) * 0.25))
    height = math.max(1, math.min(height, vim.o.lines - row - 3))
    return {
        relative = "editor", border = "rounded", width = width, height = height,
        row = row, col = math.max(0, math.floor((vim.o.columns - width - 2) * 0.5)),
    }
end

function M.style_window(win)
    vim.wo[win].winhighlight = "Normal:Normal,NormalNC:Normal,FloatBorder:Normal,FloatTitle:Normal,Search:,CurSearch:,IncSearch:"
    vim.wo[win].winblend = 0
end

function M.open_float(buf, enter, config)
    config.style = "minimal"
    local win = api.nvim_open_win(buf, enter, config)
    M.style_window(win)
    return win
end

-- Status line and window title --------------------------------------------
local function setup_statusline()
    vim.o.laststatus = 3
    vim.o.showmode = false
    vim.o.statusline = " %#StatusLineMode#%{mode()}%*  %<%f%( %m%r%) (%{len(filter(getbufinfo(), 'v:val.listed'))})%= %y  %l:%v  %p%% "
    local group = api.nvim_create_augroup("PersonalStatusline", { clear = true })
    local function redraw()
        vim.schedule(function() vim.cmd.redrawstatus() end)
    end
    api.nvim_create_autocmd({ "ModeChanged", "BufAdd", "BufDelete" }, {
        group = group, callback = redraw,
    })
    api.nvim_create_autocmd("OptionSet", {
        group = group, pattern = "buflisted", callback = redraw,
    })
end

local function setup_title()
    local title, titlestring = vim.o.title, vim.o.titlestring
    local group = api.nvim_create_augroup("BufTitle", { clear = true })
    local function restore()
        vim.o.title, vim.o.titlestring = title, titlestring
    end
    api.nvim_create_autocmd({ "BufEnter", "WinEnter" }, {
        group = group,
        callback = function()
            if vim.bo.buftype ~= "" then return restore() end
            vim.o.title = true
            vim.o.titlestring = "%t%{&modified ? ' *' : ''}"
        end,
    })
    api.nvim_create_autocmd("WinLeave", { group = group, callback = restore })
end

function M.setup()
    setup_statusline()
    setup_title()
end

return M
