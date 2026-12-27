package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&Setup{},
	&Login{},
	&ImportAccount{},
	&Sync{},
	&CreateToken{},
	&RevokeToken{},
	&SetPassword{},
	&Apps{},
	&PruneApps{},
}
