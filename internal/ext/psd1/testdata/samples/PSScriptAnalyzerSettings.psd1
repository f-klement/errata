# PSScriptAnalyzer settings for the repository
@{
    Severity     = @('Error', 'Warning')
    IncludeDefaultRules = $true
    ExcludeRules = @(
        'PSAvoidUsingWriteHost',
        'PSUseShouldProcessForStateChangingFunctions'
    )
    Rules        = @{
        PSPlaceOpenBrace           = @{
            Enable             = $true
            OnSameLine         = $true
            NewLineAfter       = $true
            IgnoreOneLineBlock = $true
        }
        PSUseConsistentIndentation = @{
            Enable          = $true
            IndentationSize = 4
            Kind            = 'space'
        }
        PSAvoidLongLines           = @{
            Enable            = $true
            MaximumLineLength = 120
        }
        PSUseCompatibleSyntax      = @{
            Enable         = $true
            TargetVersions = '5.1', '7.4'
        }
    }
}
