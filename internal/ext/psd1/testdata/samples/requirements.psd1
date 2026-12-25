@{
    PSDependOptions = @{
        Target    = 'CurrentUser'
        AddToPath = $true
    }

    Pester           = '5.5.0'
    PSScriptAnalyzer = @{ Version = '1.22.0'; Parameters = @{ AllowPrerelease = $false } }
    'BuildHelpers'   = 'latest'
    'Example/tools'  = @{
        DependencyType = 'GitHub'
        Version        = 'v2.4.1'
        Target         = '$DependencyFolder\vendor'
    }
}
