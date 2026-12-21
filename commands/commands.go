package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&CreateScheduledPlans{},
	&GenerateSwaps{},
	&GenerateVAPIDKeys{},
}
